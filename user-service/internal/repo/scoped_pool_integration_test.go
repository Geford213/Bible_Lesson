package repository

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This optional real-PostgreSQL integration test pins the pool to one backend
// and verifies transaction-local signed-context cleanup after COMMIT/ROLLBACK.
func TestSignedRLSContextDoesNotLeakAcrossPooledTransactions(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_RUNTIME_DATABASE_URL"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	}
	keyPath := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_CONTEXT_KEY_FILE"))
	if keyPath == "" {
		keyPath = strings.TrimSpace(os.Getenv("TEST_CONTEXT_HMAC_KEY_FILE"))
	}
	keyID := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_CONTEXT_KEY_ID"))
	if keyID == "" {
		keyID = strings.TrimSpace(os.Getenv("TEST_CONTEXT_KEY_ID"))
	}
	if dsn == "" || keyPath == "" || keyID == "" {
		t.Skip("set User PostgreSQL runtime DSN, test HMAC key file and key ID")
	}

	key, err := rlscontext.LoadKeyFile(keyPath)
	if err != nil {
		t.Fatalf("load test RLS signing key: %v", err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse test PostgreSQL DSN: %v", err)
	}
	cfg.MaxConns = 1
	cfg.MinConns = 1
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("open test PostgreSQL pool: %v", err)
	}
	defer pool.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping test PostgreSQL: %v", err)
	}
	scoped, err := NewSignedDatabaseExecutor(pool, key, keyID)
	if err != nil {
		t.Fatalf("create signed User executor: %v", err)
	}

	assertCleared := func(stage string) {
		t.Helper()
		var token string
		err := pool.QueryRow(ctx, "SELECT COALESCE(current_setting('app.rls_context', true), '')").Scan(&token)
		if err != nil {
			t.Fatalf("%s: inspect transaction-local signed context: %v", stage, err)
		}
		if token != "" {
			t.Fatalf("%s: signed RLS context leaked across transaction boundary", stage)
		}
	}

	serviceCtx := withUserServiceRLSContext(ctx)
	if _, err := scoped.Exec(serviceCtx, "SELECT 1"); err != nil {
		t.Fatalf("execute signed transaction and commit: %v", err)
	}
	assertCleared("after commit")

	// Exercise the durable cross-service role-command ledger against the real
	// migrated User schema. A repeated key must retain its first target revision
	// even when the caller observes a newer target snapshot on retry.
	managementRepo := NewStaffManagementRepository(scoped)
	const commandKey = "d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1"
	reservedRevision, err := managementRepo.ReserveStaffAuthorizationCommand(
		serviceCtx, commandKey, 10001, 10002, "grant", "curator", 2,
	)
	if err != nil || reservedRevision != 2 {
		t.Fatalf("reserve durable User authorization command: revision=%d err=%v", reservedRevision, err)
	}
	replayedRevision, err := managementRepo.ReserveStaffAuthorizationCommand(
		serviceCtx, commandKey, 10001, 10002, "grant", "curator", 3,
	)
	if err != nil || replayedRevision != 2 {
		t.Fatalf("replay must retain first target revision 2: revision=%d err=%v", replayedRevision, err)
	}
	if _, err := managementRepo.ReserveStaffAuthorizationCommand(
		serviceCtx, commandKey, 10001, 10003, "grant", "curator", 3,
	); !errors.Is(err, ErrConflict) {
		t.Fatalf("same idempotency key with another target error=%v, want conflict", err)
	}
	if err := managementRepo.CompleteStaffAuthorizationCommand(serviceCtx, commandKey, 3); err != nil {
		t.Fatalf("complete durable User authorization command: %v", err)
	}
	if err := managementRepo.CompleteStaffAuthorizationCommand(serviceCtx, commandKey, 3); err != nil {
		t.Fatalf("repeat same durable command completion: %v", err)
	}
	if err := managementRepo.CompleteStaffAuthorizationCommand(serviceCtx, commandKey, 4); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting completion revision error=%v, want conflict", err)
	}
	missingKey := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	if err := managementRepo.CompleteStaffAuthorizationCommand(serviceCtx, missingKey, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("completion of missing command error=%v, want not found", err)
	}
	var storedExpectedRevision, storedResultRevision int64
	var completed bool
	if err := scoped.QueryRow(serviceCtx, `
		SELECT expected_authorization_revision, resulting_authorization_revision,
		       completed_at IS NOT NULL
		  FROM "user".staff_authorization_commands
		 WHERE idempotency_key = $1
	`, commandKey).Scan(&storedExpectedRevision, &storedResultRevision, &completed); err != nil {
		t.Fatalf("read durable User authorization command: %v", err)
	}
	if storedExpectedRevision != 2 || storedResultRevision != 3 || !completed {
		t.Fatalf("unexpected durable User authorization command state: expected=%d result=%d completed=%t",
			storedExpectedRevision, storedResultRevision, completed)
	}

	const noOpCommandKey = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	if revision, err := managementRepo.ReserveStaffAuthorizationCommand(
		serviceCtx, noOpCommandKey, 10001, 10003, "revoke", "curator", 5,
	); err != nil || revision != 5 {
		t.Fatalf("reserve no-op User command: revision=%d err=%v", revision, err)
	}
	if err := managementRepo.CompleteStaffAuthorizationCommand(serviceCtx, noOpCommandKey, 5); err != nil {
		t.Fatalf("complete no-op command without revision increment: %v", err)
	}
	assertCleared("after durable authorization command transactions")

	if _, err := scoped.Exec(serviceCtx, "SELECT 1/0"); err == nil {
		t.Fatal("expected statement error to force rollback")
	}
	assertCleared("after rollback")

	// An unsigned legacy identity GUC must remain irrelevant; only the signed
	// token is used by User policies and the Platform verifier.
	if _, err := pool.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_student_id', '123456', true)"); err != nil {
		t.Fatalf("set legacy unsigned GUC for negative test: %v", err)
	}
	assertCleared("after unsigned GUC transaction")
}
