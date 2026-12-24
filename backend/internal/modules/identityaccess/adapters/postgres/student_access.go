package postgres

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StudentAccessRepository reads Identity-owned account status and participates
// in a caller-owned student Unit of Work when a lock is required.
type StudentAccessRepository struct {
	runtimePool *pgxpool.Pool
}

func NewStudentAccessRepository(runtimePool *pgxpool.Pool) *StudentAccessRepository {
	return &StudentAccessRepository{runtimePool: runtimePool}
}

var _ ports.StudentAccessRepository = (*StudentAccessRepository)(nil)

// CheckActiveStudent is an advisory read. Outside a student Unit of Work it
// opens a short RLS-scoped transaction; inside one it reuses the ambient executor.
func (r *StudentAccessRepository) CheckActiveStudent(
	ctx context.Context,
	studentID domain.StudentID,
) error {
	if r == nil || r.runtimePool == nil || ctx == nil {
		return domain.ErrInvalidState
	}
	if !studentID.Valid() {
		return domain.ErrInvalidInput
	}

	if executor, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx); ok {
		if scopedStudentID != int64(studentID) {
			return domain.ErrInvalidState
		}
		return checkActiveStudent(ctx, executor, studentID, false)
	}

	tx, err := r.runtimePool.Begin(ctx)
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx,
		"SELECT set_config('app.rls_student_id', $1, true), set_config('app.rls_telegram_id', '', true)",
		scopeIdentityID(int64(studentID)),
	); err != nil {
		return mapIdentityDBError(err)
	}
	if err := checkActiveStudent(ctx, tx, studentID, false); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return mapIdentityDBError(err)
	}
	return nil
}

// EnsureActiveStudent requires the exact student transaction established by
// the owning Unit of Work. FOR UPDATE closes the race between the advisory
// preflight and the business write, and the lock remains held through commit.
func (r *StudentAccessRepository) EnsureActiveStudent(
	ctx context.Context,
	studentID domain.StudentID,
) error {
	if r == nil || r.runtimePool == nil || ctx == nil {
		return domain.ErrInvalidState
	}
	if !studentID.Valid() {
		return domain.ErrInvalidInput
	}
	executor, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx)
	if !ok || executor == nil || scopedStudentID != int64(studentID) {
		return domain.ErrInvalidState
	}
	return checkActiveStudent(ctx, executor, studentID, true)
}

func checkActiveStudent(
	ctx context.Context,
	executor platformpostgres.Executor,
	studentID domain.StudentID,
	lock bool,
) error {
	query := "SELECT account_status FROM public.students WHERE id = $1"
	if lock {
		query += " FOR UPDATE"
	}

	var status string
	err := executor.QueryRow(ctx, query, int64(studentID)).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapIdentityDBError(err)
	}
	if domain.AccountStatus(status) != domain.AccountStatusActive {
		return domain.ErrStudentInactive
	}
	return nil
}
