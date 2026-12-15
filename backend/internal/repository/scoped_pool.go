package repository

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// studentRLSIdentity is attached only by repository methods after they receive
// an authenticated student identity from the application/service layer.
type studentRLSIdentity struct {
	studentID  int64
	telegramID int64
}

type studentRLSContextKey struct{}

func withStudentRLS(ctx context.Context, studentID int64) context.Context {
	if studentID <= 0 {
		return ctx
	}
	return context.WithValue(ctx, studentRLSContextKey{}, studentRLSIdentity{studentID: studentID})
}

func withTelegramRLS(ctx context.Context, telegramID int64) context.Context {
	if telegramID <= 0 {
		return ctx
	}
	return context.WithValue(ctx, studentRLSContextKey{}, studentRLSIdentity{telegramID: telegramID})
}

// scopedPool starts a short transaction for each standalone operation so
// transaction-local PostgreSQL settings cannot leak across pooled connections.
// Explicit student scopes activate owner-only RLS; unscoped repository work
// (curator/admin APIs and durable background workers) keeps the existing
// trusted-service behavior.
type scopedPool struct {
	pool *pgxpool.Pool
}

func newScopedPool(pool *pgxpool.Pool) *scopedPool {
	return &scopedPool{pool: pool}
}

func (p *scopedPool) begin(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
	if p == nil || p.pool == nil {
		return nil, errors.New("repository database pool is not configured")
	}
	tx, err := p.pool.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}

	identity, scoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity)
	systemAccess := "on"
	if scoped {
		systemAccess = "off"
	}
	_, err = tx.Exec(ctx, `
		SELECT
			set_config('app.rls_system_access', $1, true),
			set_config('app.rls_student_id', $2, true),
			set_config('app.rls_telegram_id', $3, true)
	`, systemAccess, scopeID(identity.studentID), scopeID(identity.telegramID))
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return tx, nil
}

func scopeID(value int64) string {
	if value <= 0 {
		return ""
	}
	return strconv.FormatInt(value, 10)
}

func (p *scopedPool) Begin(ctx context.Context) (pgx.Tx, error) {
	return p.begin(ctx, pgx.TxOptions{})
}

func (p *scopedPool) BeginTx(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
	return p.begin(ctx, options)
}

func (p *scopedPool) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	tx, err := p.begin(ctx, pgx.TxOptions{})
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	tag, err := tx.Exec(ctx, sql, arguments...)
	if err != nil {
		_ = tx.Rollback(ctx)
		return pgconn.CommandTag{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return pgconn.CommandTag{}, err
	}
	return tag, nil
}

func (p *scopedPool) QueryRow(ctx context.Context, sql string, arguments ...any) pgx.Row {
	tx, err := p.begin(ctx, pgx.TxOptions{})
	if err != nil {
		return errorRow{err: err}
	}
	return scopedRow{row: tx.QueryRow(ctx, sql, arguments...), tx: tx, ctx: ctx}
}

func (p *scopedPool) Query(ctx context.Context, sql string, arguments ...any) (pgx.Rows, error) {
	tx, err := p.begin(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, sql, arguments...)
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return &scopedRows{Rows: rows, tx: tx, ctx: ctx}, nil
}

type errorRow struct{ err error }

func (r errorRow) Scan(...any) error { return r.err }

type scopedRow struct {
	row pgx.Row
	tx  pgx.Tx
	ctx context.Context
}

func (r scopedRow) Scan(destination ...any) error {
	if err := r.row.Scan(destination...); err != nil {
		_ = r.tx.Rollback(r.ctx)
		return err
	}
	return r.tx.Commit(r.ctx)
}

type scopedRows struct {
	pgx.Rows
	tx        pgx.Tx
	ctx       context.Context
	finished  bool
	scanErr   error
	finishErr error
}

func (r *scopedRows) Next() bool {
	if r.finished {
		return false
	}
	next := r.Rows.Next()
	if !next {
		r.finish()
	}
	return next
}

func (r *scopedRows) Scan(destination ...any) error {
	err := r.Rows.Scan(destination...)
	if err != nil {
		r.scanErr = err
		r.finish()
	}
	return err
}

func (r *scopedRows) Err() error {
	err := r.Rows.Err()
	if !r.finished && err != nil {
		r.finish()
	}
	return errors.Join(err, r.finishErr)
}

func (r *scopedRows) Close() {
	r.finish()
}

func (r *scopedRows) finish() {
	if r.finished {
		return
	}
	r.finished = true
	rowsErr := r.Rows.Err()
	r.Rows.Close()
	if r.scanErr != nil || rowsErr != nil {
		r.finishErr = errors.Join(r.scanErr, rowsErr, r.tx.Rollback(r.ctx))
		return
	}
	r.finishErr = r.tx.Commit(r.ctx)
}
