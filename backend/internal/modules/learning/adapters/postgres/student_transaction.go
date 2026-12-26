package postgres

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
)

type studentTransactionRunner interface {
	Within(context.Context, func(context.Context) error) error
}

// withinStudentTransaction joins an existing Student Unit of Work when its
// scope matches. For a generic ambient Platform transaction, it installs the
// student RLS identity and adds the Student transaction marker so Learning
// stores and peer-module adapters reuse the same restricted Executor.
func withinStudentTransaction(
	ctx context.Context,
	runner studentTransactionRunner,
	studentID domain.StudentID,
	work func(context.Context, platformpostgres.Executor) error,
) error {
	if ctx == nil || work == nil {
		return domain.ErrInvalidState
	}
	if !studentID.IsValid() {
		return domain.ErrInvalidIdentifier
	}
	if runner == nil {
		return ErrDatabaseUnavailable
	}

	return runner.Within(ctx, func(transactionCtx context.Context) error {
		if transactionCtx == nil {
			return domain.ErrInvalidState
		}

		if executor, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(transactionCtx); ok {
			if scopedStudentID != int64(studentID) {
				return ErrTransactionScope
			}
			return work(transactionCtx, executor)
		}

		executor, ok := platformpostgres.ExecutorFromContext(transactionCtx)
		if !ok {
			return ErrTransactionRequired
		}
		if err := setStudentRLS(transactionCtx, executor, studentID); err != nil {
			return err
		}

		studentCtx := platformpostgres.WithStudentTransaction(transactionCtx, executor, int64(studentID))
		return work(studentCtx, executor)
	})
}
