package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Executor is the smallest query surface shared by pgx transactions and
// transaction-aware module adapters. It intentionally excludes Begin, Commit,
// and Rollback so consumers cannot accidentally create nested transactions.
type Executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// restrictedExecutor prevents callers from recovering the underlying pgx.Tx
// through a type assertion on the public Executor interface.
type restrictedExecutor struct {
	delegate Executor
}

func (e restrictedExecutor) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return e.delegate.Exec(ctx, sql, args...)
}

func (e restrictedExecutor) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return e.delegate.Query(ctx, sql, args...)
}

func (e restrictedExecutor) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return e.delegate.QueryRow(ctx, sql, args...)
}

func limitExecutor(executor Executor) Executor {
	if executor == nil {
		return nil
	}
	if _, ok := executor.(restrictedExecutor); ok {
		return executor
	}
	return restrictedExecutor{delegate: executor}
}

type transactionContextKey struct{}

type transactionContext struct {
	executor Executor
}

type studentTransactionContextKey struct{}

type studentTransaction struct {
	executor  Executor
	studentID int64
}

// WithStudentTransaction attaches an existing transaction to a context for
// transaction-aware module adapters. The transaction remains owned by the
// Unit of Work that created it; consumers receive only a restricted Executor.
//
// The generic transaction marker lets TransactionRunner join the existing
// Student Unit of Work without opening an independent nested transaction.
func WithStudentTransaction(ctx context.Context, executor Executor, studentID int64) context.Context {
	if ctx == nil || executor == nil || studentID <= 0 {
		return ctx
	}

	executor = limitExecutor(executor)
	studentCtx := context.WithValue(ctx, studentTransactionContextKey{}, studentTransaction{
		executor:  executor,
		studentID: studentID,
	})
	return context.WithValue(studentCtx, transactionContextKey{}, transactionContext{
		executor: executor,
	})
}

// StudentTransactionFromContext returns the existing transaction executor and
// its RLS student identity. A false result means no student Unit of Work exists.
func StudentTransactionFromContext(ctx context.Context) (Executor, int64, bool) {
	if ctx == nil {
		return nil, 0, false
	}
	transaction, ok := ctx.Value(studentTransactionContextKey{}).(studentTransaction)
	if !ok || transaction.executor == nil || transaction.studentID <= 0 {
		return nil, 0, false
	}
	return transaction.executor, transaction.studentID, true
}

// ExecutorFromContext returns the restricted query executor associated with an
// active Platform transaction or legacy Student Unit of Work. It never exposes
// pgx.Tx or transaction lifecycle methods.
func ExecutorFromContext(ctx context.Context) (Executor, bool) {
	if ctx == nil {
		return nil, false
	}

	if transaction, ok := ctx.Value(transactionContextKey{}).(transactionContext); ok &&
		transaction.executor != nil {
		return transaction.executor, true
	}

	// Preserve compatibility with contexts created by the Student transaction
	// marker while keeping StudentTransactionFromContext unchanged.
	executor, _, ok := StudentTransactionFromContext(ctx)
	if !ok {
		return nil, false
	}
	return executor, true
}

// HasTransaction reports whether this context is already inside a Platform
// transaction or a student Unit of Work. It is used to prevent nested Begin.
func HasTransaction(ctx context.Context) bool {
	_, ok := ExecutorFromContext(ctx)
	return ok
}
