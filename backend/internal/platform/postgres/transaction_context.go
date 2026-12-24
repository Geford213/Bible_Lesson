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

type studentTransactionContextKey struct{}

type studentTransaction struct {
	executor  Executor
	studentID int64
}

// WithStudentTransaction attaches an existing transaction to a context for
// transaction-aware module adapters. The transaction remains owned by the
// Unit of Work that created it; consumers receive only Executor.
func WithStudentTransaction(ctx context.Context, executor Executor, studentID int64) context.Context {
	if ctx == nil || executor == nil || studentID <= 0 {
		return ctx
	}
	return context.WithValue(ctx, studentTransactionContextKey{}, studentTransaction{
		executor:  executor,
		studentID: studentID,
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

// HasTransaction reports whether this context is already inside a student
// Unit of Work. It is used to reject nested transaction runners.
func HasTransaction(ctx context.Context) bool {
	_, _, ok := StudentTransactionFromContext(ctx)
	return ok
}
