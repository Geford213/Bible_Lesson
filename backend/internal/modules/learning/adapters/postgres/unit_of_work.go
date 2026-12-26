package postgres

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrDatabaseUnavailable = errors.New("learning postgres: runtime database is not configured")
	ErrNestedUnitOfWork    = errors.New("learning postgres: nested student Unit of Work is not allowed")
	ErrTransactionRequired = errors.New("learning postgres: operation requires an active student Unit of Work")
	ErrTransactionScope    = errors.New("learning postgres: transaction student scope does not match operation")
)

// StudentUnitOfWork owns the transaction-local RLS identity for one student.
// TransactionRunner owns Begin, Commit and Rollback. A call made inside an
// ambient Platform transaction joins it and never creates a nested transaction.
type StudentUnitOfWork struct {
	runtimePool *pgxpool.Pool
	runner      studentTransactionRunner
}

func NewStudentUnitOfWork(runtimePool *pgxpool.Pool) *StudentUnitOfWork {
	return &StudentUnitOfWork{
		runtimePool: runtimePool,
		runner:      platformpostgres.NewTransactionRunner(runtimePool),
	}
}

var _ ports.StudentUnitOfWork = (*StudentUnitOfWork)(nil)

func (uow *StudentUnitOfWork) WithinStudent(
	ctx context.Context,
	studentID domain.StudentID,
	work func(context.Context) error,
) error {
	if uow == nil || uow.runtimePool == nil || uow.runner == nil {
		return ErrDatabaseUnavailable
	}
	if ctx == nil || work == nil {
		return domain.ErrInvalidState
	}
	if !studentID.IsValid() {
		return domain.ErrInvalidIdentifier
	}

	return withinStudentTransaction(ctx, uow.runner, studentID, func(transactionCtx context.Context, _ platformpostgres.Executor) error {
		return work(transactionCtx)
	})
}
