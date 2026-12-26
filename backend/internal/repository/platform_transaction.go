package repository

import (
	"context"
	"errors"
	"strconv"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
)

var errPlatformTransactionExecutorUnavailable = errors.New("repository transaction executor is unavailable")

type trustedSystemTransactionContextKey struct{}

type platformTransactionRunner interface {
	Within(context.Context, func(context.Context) error) error
}

func withinPlatformTransaction(
	ctx context.Context,
	runner platformTransactionRunner,
	work func(context.Context, platformpostgres.Executor) error,
) error {
	if ctx == nil || runner == nil || work == nil {
		return errPlatformTransactionExecutorUnavailable
	}
	return runner.Within(ctx, func(transactionCtx context.Context) error {
		executor, ok := platformpostgres.ExecutorFromContext(transactionCtx)
		if !ok {
			return errPlatformTransactionExecutorUnavailable
		}
		return work(transactionCtx, executor)
	})
}

// withStudentTransactionScope reuses a matching Student scope or installs the
// transaction-local RLS identity on the current Platform Executor.
func withStudentTransactionScope(
	ctx context.Context,
	executor platformpostgres.Executor,
	studentID int64,
) (context.Context, error) {
	if ctx == nil || executor == nil || studentID <= 0 {
		return nil, ErrInvalidInput
	}
	if scopedExecutor, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx); ok {
		if scopedStudentID != studentID || scopedExecutor != executor {
			return nil, ErrInvalidState
		}
		return ctx, nil
	}
	if _, err := executor.Exec(ctx, `
		SELECT set_config('app.rls_student_id', $1, true),
		       set_config('app.rls_telegram_id', '', true)
	`, strconv.FormatInt(studentID, 10)); err != nil {
		return nil, mapDatabaseError("установить контекст RLS ученика", err)
	}
	return platformpostgres.WithStudentTransaction(ctx, executor, studentID), nil
}

// validateSystemTransactionContext prevents system workflows from inheriting
// an arbitrary ambient Executor. A nested call may join only a transaction
// already marked as trusted by withinSystemPlatformTransaction.
func validateStandaloneSystemTransactionContext(ctx context.Context) error {
	if ctx == nil {
		return ErrInvalidState
	}
	if _, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity); studentScoped {
		return ErrInvalidState
	}
	if _, _, studentTransaction := platformpostgres.StudentTransactionFromContext(ctx); studentTransaction {
		return ErrInvalidState
	}
	if platformpostgres.HasTransaction(ctx) {
		trusted, _ := ctx.Value(trustedSystemTransactionContextKey{}).(bool)
		systemScoped, _ := ctx.Value(systemRLSContextKey{}).(bool)
		if !trusted || !systemScoped {
			return ErrInvalidState
		}
	}
	return nil
}

// withinSystemPlatformTransaction owns a trusted system transaction and marks
// its context so downstream repositories cannot mistake it for a Student UoW.
func withinSystemPlatformTransaction(
	ctx context.Context,
	runner platformTransactionRunner,
	work func(context.Context, platformpostgres.Executor) error,
) error {
	if err := validateStandaloneSystemTransactionContext(ctx); err != nil {
		return err
	}
	return withinPlatformTransaction(withSystemAccess(ctx), runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		trustedCtx := context.WithValue(transactionCtx, trustedSystemTransactionContextKey{}, true)
		return work(trustedCtx, executor)
	})
}
