package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"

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

type systemRLSContextKey struct{}

// withSystemAccess is reserved for repository operations that have their own
// staff/service authorization checks. Missing a student scope never grants it.
func withSystemAccess(ctx context.Context) context.Context {
	return context.WithValue(ctx, systemRLSContextKey{}, true)
}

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

// scopedPool is deny-by-default: calls without a student or explicit trusted
// context use bible_runtime. Only withSystemAccess selects the BYPASSRLS pool.
// DatabaseExecutor is the transaction-scoped PostgreSQL surface used by Lessons repositories.
type DatabaseExecutor interface {
	Begin(context.Context) (pgx.Tx, error)
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type scopedPool struct {
	studentPool *pgxpool.Pool
	systemPool  *pgxpool.Pool
	contextKey  []byte
	contextKeyID string
}

// newScopedPool keeps the existing one-pool constructor useful for focused tests.
func newScopedPool(pool *pgxpool.Pool) *scopedPool {
	return newScopedPoolWithPools(pool, pool)
}

func newScopedPoolWithPools(studentPool, systemPool *pgxpool.Pool) *scopedPool {
	return &scopedPool{studentPool: studentPool, systemPool: systemPool}
}

// NewSignedDatabaseExecutor wraps Lessons runtime PostgreSQL access in a
// transaction-bound HMAC context. Privileged repository paths stay on the
// non-BYPASSRLS runtime role and receive a signed service context.
func NewSignedDatabaseExecutor(pool *pgxpool.Pool, key []byte, keyID string) (DatabaseExecutor, error) {
	if pool == nil {
		return nil, errors.New("Lessons runtime PostgreSQL pool is required")
	}
	if len(key) != rlscontext.KeySize {
		return nil, fmt.Errorf("Lessons RLS signing key must contain %d bytes", rlscontext.KeySize)
	}
	if strings.TrimSpace(keyID) == "" {
		return nil, errors.New("Lessons RLS signing key ID is required")
	}
	return &scopedPool{
		studentPool: pool,
		systemPool: pool,
		contextKey: append([]byte(nil), key...),
		contextKeyID: strings.TrimSpace(keyID),
	}, nil
}

func (p *scopedPool) begin(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
	if p == nil {
		return nil, errors.New("repository database pool is not configured")
	}
	identity, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity)
	systemScoped, _ := ctx.Value(systemRLSContextKey{}).(bool)
	if studentScoped && systemScoped {
		return nil, errors.New("conflicting PostgreSQL student and system access contexts")
	}

	// Unmarked calls deliberately remain on bible_runtime. Only repository
	// methods that explicitly opt into withSystemAccess can use bible_system.
	selectedPool := p.studentPool
	if len(p.contextKey) == 0 && systemScoped {
		selectedPool = p.systemPool
	}
	if selectedPool == nil {
		return nil, errors.New("repository database pool is not configured")
	}
	tx, err := selectedPool.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}

	if len(p.contextKey) > 0 {
		if studentScoped && identity.studentID <= 0 {
			_ = tx.Rollback(ctx)
			return nil, errors.New("Lessons signed student context requires a canonical positive student ID")
		}
		var transactionID int64
		var backendPID int32
		if err := tx.QueryRow(ctx, "SELECT pg_catalog.txid_current(), pg_catalog.pg_backend_pid()").Scan(&transactionID, &backendPID); err != nil {
			_ = tx.Rollback(ctx)
			return nil, fmt.Errorf("read Lessons RLS transaction binding: %w", err)
		}
		nonce, err := rlscontext.NewNonce()
		if err != nil {
			_ = tx.Rollback(ctx)
			return nil, fmt.Errorf("create Lessons RLS context nonce: %w", err)
		}
		claims := rlscontext.Claims{
			KeyID: p.contextKeyID, Issuer: "lessons", Caller: "lessons-service",
			Audience: "lessons", Schema: "lessons", Resource: "lessons_data",
			Action: "access", Type: rlscontext.ServiceContext,
			TransactionID: transactionID, BackendPID: backendPID, Nonce: nonce,
			IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(2 * time.Minute),
		}
		if studentScoped {
			claims.SubjectID = scopeID(identity.studentID)
		}
		token, err := rlscontext.Sign(claims, p.contextKey)
		if err != nil {
			_ = tx.Rollback(ctx)
			return nil, fmt.Errorf("sign Lessons RLS context: %w", err)
		}
		if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
			_ = tx.Rollback(ctx)
			return nil, fmt.Errorf("install signed Lessons RLS context: %w", err)
		}
	} else if studentScoped {
		_, err = tx.Exec(ctx, `
			SELECT
				set_config('app.rls_student_id', $1, true),
				set_config('app.rls_telegram_id', $2, true)
		`, scopeID(identity.studentID), scopeID(identity.telegramID))
		if err != nil {
			_ = tx.Rollback(ctx)
			return nil, err
		}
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
