package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	learningpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/postgres"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestStudentAccessRepositoryChecksActiveStatusUnderRuntimeRLS(t *testing.T) {
	adminPool := staffAuditIntegrationPool(t)
	runtimePool := studentIdentityRuntimeIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	activeTelegramID := studentIdentityTestTelegramID()
	inactiveTelegramID := activeTelegramID + 1
	activeStudentID := createStudentIdentityFixture(t, ctx, adminPool, activeTelegramID, "Active access fixture")
	inactiveStudentID := createStudentIdentityFixture(t, ctx, adminPool, inactiveTelegramID, "Inactive access fixture")
	cleanupStudentIdentityFixtures(t, adminPool, activeTelegramID, inactiveTelegramID)

	if _, err := adminPool.Exec(ctx,
		"UPDATE public.students SET account_status = 'inactive' WHERE id = $1",
		int64(inactiveStudentID),
	); err != nil {
		t.Fatalf("deactivate identity fixture: %v", err)
	}

	repository := NewStudentAccessRepository(runtimePool)
	if err := repository.CheckActiveStudent(ctx, activeStudentID); err != nil {
		t.Fatalf("active student preflight: %v", err)
	}
	if err := repository.CheckActiveStudent(ctx, inactiveStudentID); !errors.Is(err, domain.ErrStudentInactive) {
		t.Fatalf("inactive student preflight error = %v, want ErrStudentInactive", err)
	}
	missingStudentID := domain.StudentID(int64(activeStudentID) + 900000000)
	if err := repository.CheckActiveStudent(ctx, missingStudentID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing student preflight error = %v, want ErrNotFound", err)
	}
}

func TestStudentAccessRepositoryRequiresMatchingAmbientTransactionAndLocksStudent(t *testing.T) {
	adminPool := staffAuditIntegrationPool(t)
	runtimePool := studentIdentityRuntimeIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	telegramID := studentIdentityTestTelegramID()
	otherTelegramID := telegramID + 1
	studentID := createStudentIdentityFixture(t, ctx, adminPool, telegramID, "Locked access fixture")
	otherStudentID := createStudentIdentityFixture(t, ctx, adminPool, otherTelegramID, "Other access fixture")
	cleanupStudentIdentityFixtures(t, adminPool, telegramID, otherTelegramID)

	repository := NewStudentAccessRepository(runtimePool)
	unitOfWork := learningpostgres.NewStudentUnitOfWork(runtimePool)

	if err := repository.EnsureActiveStudent(ctx, studentID); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("EnsureActiveStudent without Unit of Work error = %v, want ErrInvalidState", err)
	}

	err := unitOfWork.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		if err := repository.EnsureActiveStudent(txCtx, studentID); err != nil {
			return fmt.Errorf("active student lock: %w", err)
		}
		if err := repository.EnsureActiveStudent(txCtx, otherStudentID); !errors.Is(err, domain.ErrInvalidState) {
			return fmt.Errorf("mismatched student scope error = %v, want ErrInvalidState", err)
		}

		// A second runtime transaction with the same RLS scope must block on
		// the row lock retained by the caller's Unit of Work.
		competingTx, err := runtimePool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin competing transaction: %w", err)
		}
		defer func() { _ = competingTx.Rollback(ctx) }()
		if _, err := competingTx.Exec(ctx,
			"SELECT set_config('app.rls_student_id', $1, true), set_config('app.rls_telegram_id', '', true)",
			scopeIdentityID(int64(studentID)),
		); err != nil {
			return fmt.Errorf("set competing RLS scope: %w", err)
		}
		if _, err := competingTx.Exec(ctx, "SET LOCAL lock_timeout = '150ms'"); err != nil {
			return fmt.Errorf("set competing lock timeout: %w", err)
		}
		_, lockErr := competingTx.Exec(ctx,
			"UPDATE public.students SET preferred_name = 'lock-probe' WHERE id = $1",
			int64(studentID),
		)
		var postgresErr *pgconn.PgError
		if !errors.As(lockErr, &postgresErr) || postgresErr.Code != "55P03" {
			return fmt.Errorf("competing student update error = %v, want PostgreSQL lock timeout 55P03", lockErr)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("student Unit of Work access check: %v", err)
	}

	if _, err := adminPool.Exec(ctx,
		"UPDATE public.students SET account_status = 'inactive' WHERE id = $1",
		int64(studentID),
	); err != nil {
		t.Fatalf("deactivate locked student after Unit of Work: %v", err)
	}
	err = unitOfWork.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		return repository.EnsureActiveStudent(txCtx, studentID)
	})
	if !errors.Is(err, domain.ErrStudentInactive) {
		t.Fatalf("transactional recheck after deactivation error = %v, want ErrStudentInactive", err)
	}
}
