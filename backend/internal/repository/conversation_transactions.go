package repository

import (
	"context"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
)

// transactionRunner selects the connection pool that matches the repository's
// explicit access scope. Runtime is the default; only trusted staff operations
// opt into the system pool.
func (r *ConversationRepository) transactionRunner(ctx context.Context) platformTransactionRunner {
	if r == nil {
		return nil
	}
	studentScoped := false
	systemScoped := false
	if ctx != nil {
		_, studentScoped = ctx.Value(studentRLSContextKey{}).(studentRLSIdentity)
		systemScoped, _ = ctx.Value(systemRLSContextKey{}).(bool)
	}
	if studentScoped && systemScoped {
		return nil
	}
	if systemScoped {
		return r.systemRunner
	}
	return r.runtimeRunner
}

// executorForSystem joins an ambient Platform transaction when present. It
// rejects Student-scoped transactions rather than silently bypassing RLS.
func (r *ConversationRepository) executorForSystem(ctx context.Context) (context.Context, platformpostgres.Executor, error) {
	if r == nil || r.pool == nil || ctx == nil {
		return nil, nil, ErrInvalidState
	}
	if _, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity); studentScoped {
		return nil, nil, ErrInvalidState
	}
	if _, _, studentTransaction := platformpostgres.StudentTransactionFromContext(ctx); studentTransaction {
		return nil, nil, ErrInvalidState
	}
	systemScoped, _ := ctx.Value(systemRLSContextKey{}).(bool)
	if !systemScoped {
		return nil, nil, ErrInvalidState
	}
	if executor, ok := platformpostgres.ExecutorFromContext(ctx); ok {
		trusted, _ := ctx.Value(trustedSystemTransactionContextKey{}).(bool)
		if !trusted {
			return nil, nil, ErrInvalidState
		}
		return ctx, executor, nil
	}
	return ctx, r.pool, nil
}

// executorForStudent reuses an existing Student Unit of Work or installs the
// transaction-local RLS identity on a generic ambient Platform transaction.
// Outside a transaction it retains scopedPool's deny-by-default behavior.
func (r *ConversationRepository) executorForStudent(
	ctx context.Context,
	studentID int64,
) (context.Context, platformpostgres.Executor, error) {
	if r == nil || r.pool == nil || ctx == nil || studentID <= 0 {
		return nil, nil, ErrInvalidInput
	}
	if systemScoped, _ := ctx.Value(systemRLSContextKey{}).(bool); systemScoped {
		return nil, nil, ErrInvalidState
	}
	if executor, ok := platformpostgres.ExecutorFromContext(ctx); ok {
		transactionCtx, err := withStudentTransactionScope(ctx, executor, studentID)
		if err != nil {
			return nil, nil, err
		}
		return transactionCtx, executor, nil
	}
	return ctx, r.pool, nil
}
