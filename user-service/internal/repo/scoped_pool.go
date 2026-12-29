package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
	"strings"

	"github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// studentRLSIdentity is attached only after User has resolved the authenticated
// student or Telegram identity to its canonical User student ID.
type studentRLSIdentity struct {
	studentID int64
	telegramID int64
}

type actorRLSIdentity struct {
	staffID int64
	revision int64
	sessionToken string
}

type ActorContextSigner interface {
	SignActorRLSContext(
		context.Context,
		string,
		int64,
		int64,
		int64,
		int32,
		string,
		string,
		string,
	) (string, error)
}

type studentRLSContextKey struct{}
type systemRLSContextKey struct{}
type actorRLSContextKey struct{}

// WithActorRLS binds a staff operation to the Auth-validated staff identity and
// current authorization revision. The revision is required by C2 actor tokens.
func WithActorRLS(ctx context.Context, staffID, authorizationRevision int64, sessionTokens ...string) context.Context {
	var sessionToken string
	if len(sessionTokens) == 1 {
		sessionToken = strings.TrimSpace(sessionTokens[0])
	}
	// Always retain actor intent. Missing/invalid identity must fail in the
	// executor, never fall back to the default signed service context.
	return context.WithValue(ctx, actorRLSContextKey{}, actorRLSIdentity{
		staffID: staffID,
		revision: authorizationRevision,
		sessionToken: sessionToken,
	})
}

// ActorAuthorizationRevision returns the middleware-validated Auth revision
// associated with this request context. It never queries the User projection.
func ActorAuthorizationRevision(ctx context.Context, staffID int64) int64 {
	identity, ok := ctx.Value(actorRLSContextKey{}).(actorRLSIdentity)
	if !ok || identity.staffID != staffID {
		return 0
	}
	return identity.revision
}

// ActorRLSIdentity returns only the middleware-installed Auth actor identity.
func ActorRLSIdentity(ctx context.Context) (staffID, revision int64, ok bool) {
	identity, ok := ctx.Value(actorRLSContextKey{}).(actorRLSIdentity)
	if !ok || identity.staffID <= 0 || identity.revision <= 0 ||
		strings.TrimSpace(identity.sessionToken) == "" {
		return 0, 0, false
	}
	return identity.staffID, identity.revision, true
}

// HasActorRLSContext distinguishes an absent actor scope from a malformed one.
// Authorization code must reject malformed actor contexts rather than treating
// them as service/background contexts.
func HasActorRLSContext(ctx context.Context) bool {
	_, ok := ctx.Value(actorRLSContextKey{}).(actorRLSIdentity)
	return ok
}

// withSystemAccess marks a repository method whose API/service layer has
// already performed the relevant business authorization. It NEVER selects a
// BYPASSRLS pool; the operation still uses user_runtime and a signed context.
func withSystemAccess(ctx context.Context) context.Context {
	// Authenticated staff actor scope must never be downgraded to service.
	// Student -> service elevation is explicit at call sites that have already
	// validated the Student session and need cross-row work (e.g. coordinator
	// assignment and atomic message/outbox creation).
	if _, ok := ctx.Value(actorRLSContextKey{}).(actorRLSIdentity); ok {
		return ctx
	}
	return context.WithValue(ctx, systemRLSContextKey{}, true)
}

// withUserServiceRLSContext explicitly selects the signed User service context
// for a narrowly scoped internal repository operation. Unlike withSystemAccess,
// this helper intentionally overrides an existing actor/student scope. Callers
// MUST first authenticate the actor and validate the authoritative Auth snapshot;
// the returned context still uses user_runtime and never bypasses PostgreSQL RLS.
func withUserServiceRLSContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, systemRLSContextKey{}, true)
}


// WithUserServiceRLSContext selects the signed least-privilege User service
// context for startup maintenance operations and narrowly scoped internal work.
// Callers must authenticate and authorize any request-scoped actor before using it.
func WithUserServiceRLSContext(ctx context.Context) context.Context {
	return withUserServiceRLSContext(ctx)
}

func withStudentRLS(ctx context.Context, studentID int64) context.Context {
	if studentID <= 0 {
		// Retain the requested student scope so the executor fails closed.
		return context.WithValue(ctx, studentRLSContextKey{}, studentRLSIdentity{studentID: studentID})
	}
	// A request authenticated as staff must retain its Auth-issued actor
	// context. Repository methods still validate the requested student against
	// the current curator assignment before reading or mutating student data.
	if actor, ok := ctx.Value(actorRLSContextKey{}).(actorRLSIdentity); ok && actor.staffID > 0 {
		return ctx
	}
	if system, _ := ctx.Value(systemRLSContextKey{}).(bool); system {
		return ctx
	}
	return context.WithValue(ctx, studentRLSContextKey{}, studentRLSIdentity{studentID: studentID})
}

// Telegram ID is not a trusted Student ID. This marker is retained only to
// identify the registration path; it produces a service context until User
// resolves the Telegram identity to a canonical student row.
func withTelegramRLS(ctx context.Context, telegramID int64) context.Context {
	return context.WithValue(ctx, studentRLSContextKey{}, studentRLSIdentity{telegramID: telegramID})
}

// scopedPool owns one least-privilege user_runtime executor. Every operation
// starts a transaction, binds its txid/backend PID into an HMAC token, and sets
// app.rls_context transaction-locally. Without a configured signing key the
// executor fails closed rather than falling back to unsigned GUC identity.
type scopedPool struct {
	pool DatabaseExecutor
	key []byte
	keyID string
	actorSigner ActorContextSigner
}

func NewSignedDatabaseExecutor(pool DatabaseExecutor, key []byte, keyID string, actorSigners ...ActorContextSigner) (DatabaseExecutor, error) {
	if pool == nil {
		return nil, errors.New("User runtime PostgreSQL executor is required")
	}
	if len(key) != rlscontext.KeySize {
		return nil, fmt.Errorf("Platform RLS signing key must contain %d bytes", rlscontext.KeySize)
	}
	if keyID == "" {
		return nil, errors.New("Platform RLS signing key ID is required")
	}
	if len(actorSigners) > 1 {
		return nil, errors.New("at most one Auth actor context signer may be configured")
	}
	var actorSigner ActorContextSigner
	if len(actorSigners) == 1 {
		actorSigner = actorSigners[0]
	}
	return &scopedPool{pool: pool, key: append([]byte(nil), key...), keyID: keyID, actorSigner: actorSigner}, nil
}

// newScopedPool remains available to package tests. It has no signer and thus
// denies all protected operations; it never sets legacy unsigned GUCs.
func newScopedPool(pool *pgxpool.Pool) *scopedPool {
	return &scopedPool{pool: pool}
}

func (p *scopedPool) begin(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
	if p == nil || p.pool == nil {
		return nil, errors.New("repository database pool is not configured")
	}
	if len(p.key) != rlscontext.KeySize || p.keyID == "" {
		return nil, errors.New("signed PostgreSQL RLS context is not configured")
	}

	identity, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity)
	actor, actorScoped := ctx.Value(actorRLSContextKey{}).(actorRLSIdentity)
	systemScoped, _ := ctx.Value(systemRLSContextKey{}).(bool)
	// A narrowly scoped internal repository operation uses user_runtime plus a
	// signed service context. A staff actor retains the actor context instead of
	// inheriting a caller-supplied student ID. Neither path bypasses PostgreSQL RLS.
	if systemScoped {
		studentScoped = false
		actorScoped = false
	} else if actorScoped {
		studentScoped = false
	}
	if actorScoped && (actor.staffID <= 0 || actor.revision <= 0 || actor.sessionToken == "") {
		return nil, errors.New("invalid Auth actor authorization context")
	}
	if studentScoped && identity.studentID <= 0 && identity.telegramID <= 0 {
		return nil, errors.New("invalid User student/Telegram RLS scope")
	}
	if !actorScoped && !studentScoped && !systemScoped {
		return nil, errors.New("no explicit User PostgreSQL RLS scope was attached to this operation")
	}

	tx, err := p.pool.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}

	var transactionID int64
	var backendPID int32
	if err := tx.QueryRow(ctx, "SELECT pg_catalog.txid_current(), pg_catalog.pg_backend_pid()").Scan(&transactionID, &backendPID); err != nil {
		_ = tx.Rollback(ctx)
		return nil, fmt.Errorf("read RLS transaction binding: %w", err)
	}

	nonce, err := rlscontext.NewNonce()
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, fmt.Errorf("create RLS context nonce: %w", err)
	}
	now := time.Now().UTC()
	claims := rlscontext.Claims{
		KeyID: p.keyID,
		Issuer: "user",
		Caller: "user-service",
		Audience: "user",
		Schema: "user",
		Resource: "user_data",
		Action: "access",
		Type: rlscontext.ServiceContext,
		TransactionID: transactionID,
		BackendPID: backendPID,
		Nonce: nonce,
		IssuedAt: now,
		ExpiresAt: now.Add(2 * time.Minute),
	}
	if studentScoped && identity.studentID > 0 {
		claims.Type = rlscontext.StudentContext
		claims.SubjectID = strconv.FormatInt(identity.studentID, 10)
	}
	var token string
	if actorScoped {
		if actor.sessionToken == "" || p.actorSigner == nil {
			_ = tx.Rollback(ctx)
			return nil, errors.New("Auth actor RLS signer and validated staff session are required")
		}
		token, err = p.actorSigner.SignActorRLSContext(
			ctx,
			actor.sessionToken,
			actor.staffID,
			actor.revision,
			transactionID,
			backendPID,
			nonce,
			nonce,
			nonce,
		)
	} else {
		token, err = rlscontext.Sign(claims, p.key)
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, fmt.Errorf("sign PostgreSQL RLS context: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
		_ = tx.Rollback(ctx)
		return nil, fmt.Errorf("install transaction-local PostgreSQL RLS context: %w", err)
	}
	return tx, nil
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
	tx pgx.Tx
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
	tx pgx.Tx
	ctx context.Context
	finished bool
	scanErr error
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
