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

		executor, ok := platformpostgres.ExecutorFromContext(transactionCtx)
		if !ok {
			return ErrTransactionRequired
		}
		studentCtx, err := ensureStudentTransactionContext(transactionCtx, executor, studentID)
		if err != nil {
			return err
		}
		return work(studentCtx, executor)
	})
}

// ensureStudentTransactionContext applies transaction-local RLS identity to a
// generic ambient Executor, or verifies and reuses an existing Student scope.
func ensureStudentTransactionContext(
	ctx context.Context,
	executor platformpostgres.Executor,
	studentID domain.StudentID,
) (context.Context, error) {
	if ctx == nil || executor == nil {
		return nil, domain.ErrInvalidState
	}
	if !studentID.IsValid() {
		return nil, domain.ErrInvalidIdentifier
	}
	if scopedExecutor, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx); ok {
		if scopedStudentID != int64(studentID) || scopedExecutor != executor {
			return nil, ErrTransactionScope
		}
		return ctx, nil
	}
	if err := setStudentRLS(ctx, executor, studentID); err != nil {
		return nil, err
	}
	return platformpostgres.WithStudentTransaction(ctx, executor, int64(studentID)), nil
}
