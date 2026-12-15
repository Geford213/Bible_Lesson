package bootstrapadmin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newBootstrapIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL не задан; integration test requires an isolated PostgreSQL database")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dbConfig, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse integration database URL: %v", err)
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(dbConfig.ConnConfig.Database)), "_test") {
		t.Fatalf("refusing to run bootstrap integration tests against non-test database %q", dbConfig.ConnConfig.Database)
	}

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("create integration database pool: %v", err)
	}
	if err := adminPool.Ping(ctx); err != nil {
		adminPool.Close()
		t.Fatalf("connect to integration database: %v", err)
	}

	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		adminPool.Close()
		t.Fatalf("generate isolated schema name: %v", err)
	}
	schema := "bootstrap_test_" + hex.EncodeToString(random)
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		adminPool.Close()
		t.Fatalf("create isolated integration schema: %v", err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = adminPool.Exec(ctx, "DROP SCHEMA "+quotedSchema+" CASCADE")
		adminPool.Close()
		t.Fatalf("parse integration database URL: %v", err)
	}
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = make(map[string]string)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = adminPool.Exec(ctx, "DROP SCHEMA "+quotedSchema+" CASCADE")
		adminPool.Close()
		t.Fatalf("create isolated integration pool: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		_, _ = adminPool.Exec(ctx, "DROP SCHEMA "+quotedSchema+" CASCADE")
		adminPool.Close()
		t.Fatalf("connect to isolated integration schema: %v", err)
	}

	statements := []string{
		"CREATE TABLE staff_roles (id BIGINT PRIMARY KEY, role_code TEXT NOT NULL UNIQUE)",
		"INSERT INTO staff_roles (id, role_code) VALUES (1, 'administrator')",
		"CREATE TABLE staff_accounts (id BIGSERIAL PRIMARY KEY, display_name TEXT NOT NULL, email TEXT NOT NULL, password_hash TEXT NOT NULL, account_status TEXT NOT NULL, must_change_password BOOLEAN NOT NULL DEFAULT FALSE)",
		"CREATE TABLE staff_role_assignments (id BIGSERIAL PRIMARY KEY, staff_id BIGINT NOT NULL, role_id BIGINT NOT NULL, revoked_at TIMESTAMPTZ NULL, granted_by_staff_id BIGINT NULL)",
		"CREATE TABLE audit_events (id BIGSERIAL PRIMARY KEY, actor_staff_id BIGINT NULL, action TEXT NOT NULL, entity_type TEXT NOT NULL, entity_id BIGINT NOT NULL, details JSONB NOT NULL)",
	}
	for _, statement := range statements {
		if _, err := pool.Exec(ctx, statement); err != nil {
			pool.Close()
			_, _ = adminPool.Exec(ctx, "DROP SCHEMA "+quotedSchema+" CASCADE")
			adminPool.Close()
			t.Fatalf("create isolated bootstrap fixture: %v", err)
		}
	}

	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if _, err := adminPool.Exec(cleanupCtx, "DROP SCHEMA "+quotedSchema+" CASCADE"); err != nil {
			t.Errorf("drop isolated bootstrap test schema: %v", err)
		}
		adminPool.Close()
	})
	return pool
}

func TestEnsureInitialAdministratorCreatesRotatableAccountAndOneTimeSecret(t *testing.T) {
	pool := newBootstrapIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if result, err := EnsureInitialAdministrator(ctx, pool, "owner@example.test", "", ""); err == nil || result.Created {
		t.Fatal("bootstrap must not create an account when no safe password delivery path is configured")
	}
	var accountCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_accounts").Scan(&accountCount); err != nil {
		t.Fatalf("count accounts after rejected bootstrap: %v", err)
	}
	if accountCount != 0 {
		t.Fatalf("rejected bootstrap created %d accounts, want 0", accountCount)
	}

	passwordDirectory := t.TempDir()
	if err := os.Chmod(passwordDirectory, 0o700); err != nil {
		t.Fatalf("restrict integration secret directory: %v", err)
	}
	passwordFile := filepath.Join(passwordDirectory, "initial-password")
	if _, err := pool.Exec(ctx, "DROP TABLE audit_events"); err != nil {
		t.Fatalf("prepare a database failure after password file creation: %v", err)
	}
	if _, err := EnsureInitialAdministrator(ctx, pool, "OWNER@EXAMPLE.TEST", "", passwordFile); err == nil {
		t.Fatal("bootstrap must fail while its audit table is unavailable")
	}
	pendingPassword, err := readInitialPasswordFile(passwordFile)
	if err != nil {
		t.Fatalf("pending password must survive a database error: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_accounts").Scan(&accountCount); err != nil {
		t.Fatalf("count accounts after failed transaction: %v", err)
	}
	if accountCount != 0 {
		t.Fatalf("failed bootstrap transaction left %d accounts, want 0", accountCount)
	}
	if _, err := pool.Exec(ctx, "CREATE TABLE audit_events (id BIGSERIAL PRIMARY KEY, actor_staff_id BIGINT NULL, action TEXT NOT NULL, entity_type TEXT NOT NULL, entity_id BIGINT NOT NULL, details JSONB NOT NULL)"); err != nil {
		t.Fatalf("restore audit table for bootstrap retry: %v", err)
	}

	result, err := EnsureInitialAdministrator(ctx, pool, "OWNER@EXAMPLE.TEST", "", passwordFile)
	if err != nil {
		t.Fatalf("EnsureInitialAdministrator() retry error = %v", err)
	}
	if !result.Created || result.Email != "owner@example.test" || !result.PasswordFileReady {
		t.Fatalf("unexpected bootstrap result: %+v", result)
	}

	password, err := readInitialPasswordFile(passwordFile)
	if err != nil {
		t.Fatalf("read generated bootstrap password: %v", err)
	}
	if password != pendingPassword {
		t.Fatal("bootstrap retry replaced the pending password after an ambiguous failure")
	}
	var storedHash string
	var mustChange bool
	if err := pool.QueryRow(ctx, `
		SELECT password_hash, must_change_password
		FROM staff_accounts
		WHERE email = $1
	`, result.Email).Scan(&storedHash, &mustChange); err != nil {
		t.Fatalf("read created administrator: %v", err)
	}
	if storedHash == password {
		t.Fatal("initial password was stored in plaintext")
	}
	valid, err := auth.VerifyPassword(password, storedHash)
	if err != nil || !valid {
		t.Fatalf("generated password does not verify against stored hash: valid=%v err=%v", valid, err)
	}
	if !mustChange {
		t.Fatal("generated initial password must require rotation")
	}

	var roleCount, auditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM staff_role_assignments
		WHERE staff_id = (SELECT id FROM staff_accounts WHERE email = $1) AND revoked_at IS NULL
	`, result.Email).Scan(&roleCount); err != nil {
		t.Fatalf("verify administrator role assignment: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE action = 'staff.bootstrap.admin_created'
	`).Scan(&auditCount); err != nil {
		t.Fatalf("verify bootstrap audit event: %v", err)
	}
	if roleCount != 1 || auditCount != 1 {
		t.Fatalf("bootstrap did not create its role/audit records: roles=%d audit=%d", roleCount, auditCount)
	}

	var terminal bytes.Buffer
	if err := ConsumeInitialPasswordFile(passwordFile, &terminal); err != nil {
		t.Fatalf("consume generated password once: %v", err)
	}
	if terminal.String() != password+"\n" {
		t.Fatal("operator command did not return the generated password")
	}
	if _, err := os.Stat(passwordFile); !os.IsNotExist(err) {
		t.Fatalf("one-time password file still exists, stat error = %v", err)
	}

	second, err := EnsureInitialAdministrator(ctx, pool, "owner@example.test", "", passwordFile)
	if err != nil {
		t.Fatalf("repeat bootstrap after administrator creation: %v", err)
	}
	if second.Created {
		t.Fatal("repeat bootstrap created a second active administrator")
	}
}

func TestEnsureInitialAdministratorRequiresRotationForConfiguredPassword(t *testing.T) {
	pool := newBootstrapIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const configuredPassword = "Configured-Initial-Password-123!"
	result, err := EnsureInitialAdministrator(ctx, pool, "owner@example.test", configuredPassword, "")
	if err != nil {
		t.Fatalf("EnsureInitialAdministrator() with configured password: %v", err)
	}
	if !result.Created || result.PasswordFileReady {
		t.Fatalf("unexpected bootstrap result: %+v", result)
	}

	var storedHash string
	var mustChange bool
	if err := pool.QueryRow(ctx, `
		SELECT password_hash, must_change_password
		FROM staff_accounts
		WHERE email = $1
	`, result.Email).Scan(&storedHash, &mustChange); err != nil {
		t.Fatalf("read configured-password administrator: %v", err)
	}
	valid, err := auth.VerifyPassword(configuredPassword, storedHash)
	if err != nil || !valid {
		t.Fatalf("configured initial password does not verify: valid=%v err=%v", valid, err)
	}
	if !mustChange {
		t.Fatal("configured initial password must require rotation")
	}
}

// An inactive or revoked administrator must not make the startup bootstrap
// create a replacement account. Recovery is an explicit operator action.
func TestEnsureInitialAdministratorDoesNotRebootstrapAfterAdministratorIsDisabled(t *testing.T) {
	pool := newBootstrapIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	initial, err := EnsureInitialAdministrator(
		ctx, pool, "owner@example.test", "Configured-Initial-Password-123!", "",
	)
	if err != nil {
		t.Fatalf("create initial administrator: %v", err)
	}
	if !initial.Created {
		t.Fatal("first bootstrap did not create an administrator")
	}

	if _, err := pool.Exec(ctx, `
		UPDATE staff_accounts
		SET account_status = 'inactive'
		WHERE email = $1
	`, initial.Email); err != nil {
		t.Fatalf("disable initial administrator: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE staff_role_assignments
		SET revoked_at = now()
		WHERE staff_id = (SELECT id FROM staff_accounts WHERE email = $1)
		  AND role_id = (SELECT id FROM staff_roles WHERE role_code = 'administrator')
		  AND revoked_at IS NULL
	`, initial.Email); err != nil {
		t.Fatalf("revoke initial administrator role: %v", err)
	}

	passwordDir := t.TempDir()
	passwordFile := filepath.Join(passwordDir, "replacement-password")
	result, err := EnsureInitialAdministrator(
		ctx, pool, "replacement@example.test", "", passwordFile,
	)
	if !errors.Is(err, errBootstrapAlreadyCompleted) {
		t.Fatalf("second bootstrap error = %v, want errBootstrapAlreadyCompleted", err)
	}
	if result.Created {
		t.Fatal("bootstrap must not report a replacement administrator as created")
	}

	var accountCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_accounts").Scan(&accountCount); err != nil {
		t.Fatalf("count staff accounts: %v", err)
	}
	if accountCount != 1 {
		t.Fatalf("staff account count = %d, want the original account only", accountCount)
	}
	if _, err := os.Stat(passwordFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("replacement password file must not be created, stat error = %v", err)
	}
}
