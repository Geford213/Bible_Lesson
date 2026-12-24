package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrDatabaseUnavailable = errors.New("learning postgres: runtime database is not configured")
	ErrNestedUnitOfWork     = errors.New("learning postgres: nested student Unit of Work is not allowed")
	ErrTransactionRequired = errors.New("learning postgres: operation requires an active student Unit of Work")
	ErrTransactionScope    = errors.New("learning postgres: transaction student scope does not match operation")
)

// StudentUnitOfWork owns one runtime transaction and the transaction-local RLS
// identity for a single student. The ambient context is shared by Learning and
// transaction-aware peer-module adapters; only this type may commit or roll back.
type StudentUnitOfWork struct {
	runtimePool *pgxpool.Pool
}

func NewStudentUnitOfWork(runtimePool *pgxpool.Pool) *StudentUnitOfWork {
	return &StudentUnitOfWork{runtimePool: runtimePool}
}

var _ ports.StudentUnitOfWork = (*StudentUnitOfWork)(nil)

func (uow *StudentUnitOfWork) WithinStudent(
	ctx context.Context,
	studentID domain.StudentID,
	work func(context.Context) error,
) error {
	if uow == nil || uow.runtimePool == nil {
		return ErrDatabaseUnavailable
	}
	if ctx == nil || work == nil {
		return domain.ErrInvalidState
	}
	if !studentID.IsValid() {
		return domain.ErrInvalidIdentifier
	}
	if platformpostgres.HasTransaction(ctx) {
		return ErrNestedUnitOfWork
	}

	tx, err := uow.runtimePool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin Learning student transaction: %w", err)
	}
	finished := false
	defer func() {
		if !finished {
			_ = tx.Rollback(ctx)
		}
	}()

	if _, err := tx.Exec(ctx, `
		SELECT set_config('app.rls_student_id', $1, true),
		       set_config('app.rls_telegram_id', '', true)
	`, strconv.FormatInt(int64(studentID), 10)); err != nil {
		return fmt.Errorf("set Learning student RLS identity: %w", err)
	}

	transactionContext := platformpostgres.WithStudentTransaction(ctx, tx, int64(studentID))
	if err := work(transactionContext); err != nil {
		rollbackErr := tx.Rollback(ctx)
		finished = true
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			return errors.Join(err, fmt.Errorf("rollback Learning student transaction: %w", rollbackErr))
		}
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		finished = true
		return fmt.Errorf("commit Learning student transaction: %w", err)
	}
	finished = true
	return nil
}
