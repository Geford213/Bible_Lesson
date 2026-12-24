package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	learningpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/postgres"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func referralsPolicyAdminPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; Referrals policy integration tests require the isolated test database")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	if !strings.Contains(strings.ToLower(cfg.ConnConfig.Database), "test") {
		t.Fatalf("refusing Referrals policy integration test against non-test database %q", cfg.ConnConfig.Database)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("create admin test pool: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping admin test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func referralsPolicyRuntimePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("RUNTIME_DATABASE_URL")
	if dsn == "" {
		t.Skip("RUNTIME_DATABASE_URL is not set; Referrals policy integration tests require bible_runtime")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse RUNTIME_DATABASE_URL: %v", err)
	}
	if !strings.Contains(strings.ToLower(cfg.ConnConfig.Database), "test") {
		t.Fatalf("refusing Referrals policy integration test against non-test runtime database %q", cfg.ConnConfig.Database)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("create runtime test pool: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var role string
	if err := pool.QueryRow(ctx, "SELECT current_user").Scan(&role); err != nil {
		pool.Close()
		t.Fatalf("read runtime database role: %v", err)
	}
	if role != "bible_runtime" {
		pool.Close()
		t.Fatalf("Referrals policy integration test connected as %q, want bible_runtime", role)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestStudentCourseModePolicyRepositoryUsesAmbientStudentScope(t *testing.T) {
	adminPool := referralsPolicyAdminPool(t)
	runtimePool := referralsPolicyRuntimePool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	telegramID := time.Now().UnixNano()
	var studentID, otherStudentID int64
	if err := adminPool.QueryRow(ctx,
		"INSERT INTO public.students (telegram_id, display_name) VALUES ($1, 'Referrals policy default') RETURNING id",
		telegramID,
	).Scan(&studentID); err != nil {
		t.Fatalf("create default-policy student: %v", err)
	}
	if err := adminPool.QueryRow(ctx,
		"INSERT INTO public.students (telegram_id, display_name) VALUES ($1, 'Referrals policy override') RETURNING id",
		telegramID+1,
	).Scan(&otherStudentID); err != nil {
		t.Fatalf("create override-policy student: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = adminPool.Exec(cleanupCtx,
			"DELETE FROM public.students WHERE id IN ($1, $2)", studentID, otherStudentID,
		)
	})

	if _, err := adminPool.Exec(ctx,
		"INSERT INTO public.student_course_mode_policies (student_id, course_mode_policy) VALUES ($1, 'curator_only')",
		otherStudentID,
	); err != nil {
		t.Fatalf("create curator-only override: %v", err)
	}

	reader := NewStudentCourseModePolicyRepository()
	unitOfWork := learningpostgres.NewStudentUnitOfWork(runtimePool)

	if _, err := reader.GetForStudent(ctx, domain.StudentID(studentID)); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("GetForStudent without Unit of Work error = %v, want ErrInvalidState", err)
	}

	err := unitOfWork.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		policy, err := reader.GetForStudent(txCtx, domain.StudentID(studentID))
		if err != nil {
			return fmt.Errorf("read default policy: %w", err)
		}
		if policy != domain.CourseModePolicyChoice {
			return fmt.Errorf("default policy = %q, want choice", policy)
		}
		if _, err := reader.GetForStudent(txCtx, domain.StudentID(otherStudentID)); !errors.Is(err, domain.ErrInvalidState) {
			return fmt.Errorf("mismatched student scope error = %v, want ErrInvalidState", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("read default policy under student UoW: %v", err)
	}

	err = unitOfWork.WithinStudent(ctx, learningdomain.StudentID(otherStudentID), func(txCtx context.Context) error {
		policy, err := reader.GetForStudent(txCtx, domain.StudentID(otherStudentID))
		if err != nil {
			return fmt.Errorf("read curator-only override: %w", err)
		}
		if policy != domain.CourseModePolicyCuratorOnly {
			return fmt.Errorf("override policy = %q, want curator_only", policy)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("read curator-only policy under student UoW: %v", err)
	}
}
