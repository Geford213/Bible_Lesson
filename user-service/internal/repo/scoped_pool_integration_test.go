package repository

import (
	"context"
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
