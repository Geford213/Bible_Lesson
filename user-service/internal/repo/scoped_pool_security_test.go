package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type rlsScopeTrackingExecutor struct {
	beginCalled bool
}

func (e *rlsScopeTrackingExecutor) Begin(context.Context) (pgx.Tx, error) {
	e.beginCalled = true
	return nil, errors.New("unexpected Begin")
}

func (e *rlsScopeTrackingExecutor) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	e.beginCalled = true
	return nil, errors.New("unexpected BeginTx")
}

func (e *rlsScopeTrackingExecutor) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected Exec")
}

func (e *rlsScopeTrackingExecutor) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query")
}

func (e *rlsScopeTrackingExecutor) QueryRow(context.Context, string, ...any) pgx.Row {
	return scopeErrorRow{}
}

type scopeErrorRow struct{}

func (scopeErrorRow) Scan(...any) error {
	return errors.New("unexpected QueryRow")
}

func TestSignedExecutorRejectsActorIntentWithoutAuthSession(t *testing.T) {
	executor := &rlsScopeTrackingExecutor{}
	scoped := &scopedPool{
		pool: executor,
		key: make([]byte, 32),
		keyID: "0123456789abcdef",
	}

	// Omitting the opaque session must preserve actor intent and fail closed.
	ctx := WithActorRLS(context.Background(), 42, 7)
	if _, err := scoped.Begin(ctx); err == nil {
		t.Fatal("actor context without an Auth session token was accepted")
	}
	if executor.beginCalled {
		t.Fatal("database transaction started before the Auth session was validated")
	}
}

func TestActorRLSIdentityRejectsMissingAuthSessionToken(t *testing.T) {
	ctx := WithActorRLS(context.Background(), 42, 7)
	if _, _, ok := ActorRLSIdentity(ctx); ok {
		t.Fatal("actor identity without the opaque Auth session token was accepted")
	}
	if !HasActorRLSContext(ctx) {
		t.Fatal("malformed actor context must remain distinguishable from absent context")
	}
}

func TestSignedExecutorRejectsInvalidActorIdentityInsteadOfServiceFallback(t *testing.T) {
	executor := &rlsScopeTrackingExecutor{}
	scoped := &scopedPool{
		pool: executor,
		key: make([]byte, 32),
		keyID: "0123456789abcdef",
	}
	ctx := WithActorRLS(context.Background(), 0, 0, "opaque-session-token")
	if _, err := scoped.Begin(ctx); err == nil {
		t.Fatal("invalid actor identity fell back to the signed service context")
	}
	if executor.beginCalled {
		t.Fatal("database transaction started for invalid actor identity")
	}
}

func TestSignedExecutorRejectsEmptyStudentScopeInsteadOfServiceFallback(t *testing.T) {
	executor := &rlsScopeTrackingExecutor{}
	scoped := &scopedPool{
		pool: executor,
		key: make([]byte, 32),
		keyID: "0123456789abcdef",
	}
	if _, err := scoped.Begin(withStudentRLS(context.Background(), 0)); err == nil {
		t.Fatal("empty student scope fell back to the signed service context")
	}
	if executor.beginCalled {
		t.Fatal("database transaction started for empty student scope")
	}
}

func TestWithSystemAccessPreservesAuthenticatedActorScope(t *testing.T) {
	ctx := WithActorRLS(context.Background(), 42, 7, "opaque-session-token")
	ctx = withSystemAccess(ctx)
	if _, ok := ctx.Value(actorRLSContextKey{}).(actorRLSIdentity); !ok {
		t.Fatal("withSystemAccess removed the authenticated actor scope")
	}
	if _, ok := ctx.Value(systemRLSContextKey{}).(bool); ok {
		t.Fatal("withSystemAccess downgraded the actor request to service scope")
	}
}

func TestWithSystemAccessExplicitlyElevatesVerifiedStudentWork(t *testing.T) {
	ctx := withStudentRLS(context.Background(), 880001)
	ctx = withSystemAccess(ctx)
	if system, ok := ctx.Value(systemRLSContextKey{}).(bool); !ok || !system {
		t.Fatal("explicit student service operation did not select service scope")
	}
	// Preserve the original student identity as request provenance. The signed
	// service marker takes precedence in scopedPool.begin and is what determines
	// the PostgreSQL RLS principal for this explicitly authorized operation.
	if identity, ok := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity); !ok || identity.studentID != 880001 {
		t.Fatal("explicit service elevation lost the original student request provenance")
	}
}

func TestWithSystemAccessMarksOnlyUnscopedInternalWork(t *testing.T) {
	ctx := withSystemAccess(context.Background())
	system, ok := ctx.Value(systemRLSContextKey{}).(bool)
	if !ok || !system {
		t.Fatal("unscoped internal work was not marked as service work")
	}
}

func TestSignedExecutorRejectsUnscopedRepositoryOperation(t *testing.T) {
	executor := &rlsScopeTrackingExecutor{}
	scoped := &scopedPool{
		pool: executor,
		key: make([]byte, 32),
		keyID: "0123456789abcdef",
	}
	if _, err := scoped.Begin(context.Background()); err == nil {
		t.Fatal("repository operation without an explicit RLS scope was accepted")
	}
	if executor.beginCalled {
		t.Fatal("database transaction started for an unscoped repository operation")
	}
}

func TestWithUserServiceRLSContextExplicitlyOverridesActorScope(t *testing.T) {
	actorCtx := WithActorRLS(context.Background(), 42, 7, "opaque-session-token")
	serviceCtx := withUserServiceRLSContext(actorCtx)

	if _, ok := serviceCtx.Value(actorRLSContextKey{}).(actorRLSIdentity); !ok {
		t.Fatal("explicit service context should retain actor metadata for application/audit use")
	}
	if system, ok := serviceCtx.Value(systemRLSContextKey{}).(bool); !ok || !system {
		t.Fatal("explicit trusted User service operation did not select signed service scope")
	}

	// The ordinary helper must not silently undo an explicit, reviewed service
	// operation; it preserves existing actor semantics and never elevates alone.
	again := withSystemAccess(actorCtx)
	if _, ok := again.Value(systemRLSContextKey{}).(bool); ok {
		t.Fatal("ordinary withSystemAccess unexpectedly elevated an actor request")
	}
}
