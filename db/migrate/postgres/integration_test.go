package postgres

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/db/migrate/catalog"
	"github.com/jackc/pgx/v5"
)

const testMigratorRole = "tele_arch_migrator"

const errNoPostgresTestServer = "no isolated PostgreSQL integration test server: set TELE_ARCH_MIGRATION_TEST_DATABASE_URL or install Docker"

type integrationEnvironment struct {
	adminURL    string
	migratorURL string
	admin       *pgx.Conn
	containerID string
}

func TestPostgreSQLIntegration(t *testing.T) {
	env, err := startIntegrationEnvironment(t)
	if err != nil {
		if strings.Contains(err.Error(), errNoPostgresTestServer) {
			t.Skip(err.Error())
		}
		t.Fatal(err)
	}
	t.Cleanup(env.cleanup)

	t.Run("identity security and fixed policy", func(t *testing.T) {
		adminRunner, err := NewRunner(context.Background(), env.admin, DefaultConfig())
		if !errors.Is(err, ErrRoleSecurityViolation) {
			if adminRunner != nil {
				_ = adminRunner.Close(context.Background())
			}
			t.Fatalf("expected superuser rejection, got runner=%v err=%v", adminRunner, err)
		}
		if env.admin.IsClosed() {
			t.Fatal("NewRunner closed the caller-owned connection after constructor failure")
		}

		delegatedConn, err := pgx.Connect(context.Background(), env.adminURL)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := delegatedConn.Exec(context.Background(), `SET ROLE tele_arch_migrator`); err != nil {
			_ = delegatedConn.Close(context.Background())
			t.Fatal(err)
		}
		_, delegatedErr := NewRunner(context.Background(), delegatedConn, DefaultConfig())
		_ = delegatedConn.Close(context.Background())
		if !errors.Is(delegatedErr, ErrRoleSecurityViolation) {
			t.Fatalf("expected superuser session-user rejection after SET ROLE, got %v", delegatedErr)
		}

		if _, err := normalizeConfig(Config{ExpectedRole: "postgres"}); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("expected config policy rejection, got %v", err)
		}

		if _, err := env.admin.Exec(context.Background(), `CREATE ROLE tele_arch_runtime_test NOLOGIN NOSUPERUSER NOBYPASSRLS`); err != nil {
			t.Fatalf("create runtime-role negative test: %v", err)
		}
		if _, err := env.admin.Exec(context.Background(), `GRANT tele_arch_runtime_test TO tele_arch_migrator`); err != nil {
			t.Fatal(err)
		}
		runtimeConn, err := pgx.Connect(context.Background(), env.migratorURL)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runtimeConn.Exec(context.Background(), `SET ROLE tele_arch_runtime_test`); err != nil {
			_ = runtimeConn.Close(context.Background())
			t.Fatal(err)
		}
		_, runtimeRunnerErr := NewRunner(context.Background(), runtimeConn, DefaultConfig())
		_ = runtimeConn.Close(context.Background())
		if !errors.Is(runtimeRunnerErr, ErrRoleSecurityViolation) {
			t.Fatalf("expected runtime role rejection, got %v", runtimeRunnerErr)
		}
		_, _ = env.admin.Exec(context.Background(), `REVOKE tele_arch_runtime_test FROM tele_arch_migrator`)
		_, _ = env.admin.Exec(context.Background(), `DROP ROLE tele_arch_runtime_test`)

		otherDatabaseConn, connectErr := pgx.Connect(context.Background(), env.adminURLToDatabase("postgres"))
		if connectErr != nil {
			t.Fatalf("connect to secondary test database for identity check: %v", connectErr)
		}
		_, runnerErr := NewRunner(context.Background(), otherDatabaseConn, DefaultConfig())
		if !errors.Is(runnerErr, ErrDatabaseIdentityMismatch) {
			_ = otherDatabaseConn.Close(context.Background())
			t.Fatalf("expected database mismatch rejection, got %v", runnerErr)
		}
		_ = otherDatabaseConn.Close(context.Background())

		if _, err := env.admin.Exec(context.Background(), `ALTER ROLE tele_arch_migrator BYPASSRLS`); err != nil {
			t.Fatalf("enable BYPASSRLS for negative test: %v", err)
		}
		conn, err := pgx.Connect(context.Background(), env.migratorURL)
		if err != nil {
			t.Fatalf("connect as migration role: %v", err)
		}
		_, runnerErr = NewRunner(context.Background(), conn, DefaultConfig())
		_ = conn.Close(context.Background()) // constructor failure retains caller ownership.
		if !errors.Is(runnerErr, ErrRoleSecurityViolation) {
			t.Fatalf("expected NOBYPASSRLS enforcement, got %v", runnerErr)
		}
		if _, err := env.admin.Exec(context.Background(), `ALTER ROLE tele_arch_migrator NOBYPASSRLS`); err != nil {
			t.Fatalf("restore migration role attributes: %v", err)
		}
	})

	t.Run("status and version do not create missing history", func(t *testing.T) {
		env.clearHistory(t)
		runner := env.newRunner(t)
		migration := integrationMigration(1, "pending", "SELECT 1;")
		statuses, err := runner.Status(context.Background(), []catalog.Migration{migration})
		if err != nil {
			t.Fatalf("Status on missing history: %v", err)
		}
		if len(statuses) != 1 || statuses[0].Applied || statuses[0].AppliedAt != nil || statuses[0].ExecutionDuration != 0 {
			t.Fatalf("unexpected pending status: %#v", statuses)
		}
		version, found, err := runner.Version(context.Background())
		if err != nil || found || version != 0 {
			t.Fatalf("Version on missing history = (%d, %v, %v)", version, found, err)
		}
		var exists bool
		if err := env.admin.QueryRow(context.Background(), `SELECT to_regclass('public.tele_arch_schema_migrations') IS NOT NULL`).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Fatal("read-only Status/Version unexpectedly created migration history")
		}
	})

	t.Run("Status and Version on an existing empty history", func(t *testing.T) {
		env.clearHistory(t)
		runner := env.newRunner(t)
		if err := runner.Up(context.Background(), nil); err != nil {
			t.Fatalf("Up with an empty catalog should initialize history: %v", err)
		}
		statuses, err := runner.Status(context.Background(), []catalog.Migration{integrationMigration(1, "empty", "SELECT 1;")})
		if err != nil || len(statuses) != 1 || statuses[0].Applied {
			t.Fatalf("unexpected status with empty history: %#v, %v", statuses, err)
		}
		version, found, err := runner.Version(context.Background())
		if err != nil || found || version != 0 {
			t.Fatalf("Version on empty history = (%d, %v, %v)", version, found, err)
		}
	})


	t.Run("transaction-local owner role is restored before history write", func(t *testing.T) {
		env.clearHistory(t)
		if _, err := env.admin.Exec(context.Background(), "CREATE ROLE user_owner NOLOGIN NOSUPERUSER NOBYPASSRLS"); err != nil {
			t.Fatalf("create transaction-local owner test role: %v", err)
		}
		if _, err := env.admin.Exec(context.Background(), "GRANT user_owner TO tele_arch_migrator WITH INHERIT FALSE, SET TRUE"); err != nil {
			t.Fatalf("grant transaction-local owner role to migrator: %v", err)
		}
		if _, err := env.admin.Exec(context.Background(), "GRANT USAGE, CREATE ON SCHEMA public TO user_owner"); err != nil {
			t.Fatalf("grant test schema privileges: %v", err)
		}

		runner := env.newRunner(t)
		migration := integrationMigration(1, "local_owner_role",
			"SET LOCAL ROLE user_owner;\n"+
			"CREATE TABLE public.b2_local_role_probe (id integer PRIMARY KEY);")
		if err := runner.Up(context.Background(), []catalog.Migration{migration}); err != nil {
			t.Fatalf("Up with transaction-local owner role: %v", err)
		}

		var currentUser, tableOwner string
		if err := runner.conn.QueryRow(context.Background(), "SELECT current_user").Scan(&currentUser); err != nil {
			t.Fatalf("read restored migration role: %v", err)
		}
		if currentUser != testMigratorRole {
			t.Fatalf("current_user after migration = %q, want %q", currentUser, testMigratorRole)
		}
		if err := env.admin.QueryRow(context.Background(), "SELECT pg_catalog.pg_get_userbyid(rel.relowner) FROM pg_catalog.pg_class AS rel WHERE rel.oid = 'public.b2_local_role_probe'::regclass").Scan(&tableOwner); err != nil {
			t.Fatalf("read migration-created table owner: %v", err)
		}
		if tableOwner != "user_owner" {
			t.Fatalf("migration-created table owner = %q, want user_owner", tableOwner)
		}
		var historyCount int
		if err := env.admin.QueryRow(context.Background(), "SELECT count(*) FROM public.tele_arch_schema_migrations WHERE version = 1").Scan(&historyCount); err != nil {
			t.Fatalf("read migration history after role switch: %v", err)
		}
		if historyCount != 1 {
			t.Fatalf("history rows after transaction-local role switch = %d, want 1", historyCount)
		}
	})

	t.Run("initial application repeat history timestamp and duration", func(t *testing.T) {
		env.clearHistory(t)
		runner := env.newRunner(t)
		migration := integrationMigration(1, "initial", "SELECT pg_sleep(0.02);")
		if err := runner.Up(context.Background(), []catalog.Migration{migration}); err != nil {
			t.Fatalf("initial Up: %v", err)
		}
		if err := runner.Up(context.Background(), []catalog.Migration{migration}); err != nil {
			t.Fatalf("repeat Up: %v", err)
		}

		var count int
		var checksumLength int
		var appliedAt time.Time
		var durationNS int64
		if err := env.admin.QueryRow(context.Background(), `
			SELECT count(*), max(length(rtrim(checksum::text))), max(applied_at), max(execution_duration_ns)
			FROM public.tele_arch_schema_migrations WHERE version = 1
		`).Scan(&count, &checksumLength, &appliedAt, &durationNS); err != nil {
			t.Fatalf("read inserted history: %v", err)
		}
		if count != 1 || checksumLength != 64 || appliedAt.IsZero() || durationNS <= 0 {
			t.Fatalf("invalid history row: count=%d checksum_length=%d applied_at=%v duration_ns=%d", count, checksumLength, appliedAt, durationNS)
		}
		statuses, err := runner.Status(context.Background(), []catalog.Migration{migration})
		if err != nil {
			t.Fatalf("Status after Up: %v", err)
		}
		if len(statuses) != 1 || !statuses[0].Applied || statuses[0].AppliedAt == nil || statuses[0].ExecutionDuration != time.Duration(durationNS) {
			t.Fatalf("status does not reflect persisted metadata: %#v", statuses)
		}
		version, found, err := runner.Version(context.Background())
		if err != nil || !found || version != 1 {
			t.Fatalf("Version after Up = (%d, %v, %v)", version, found, err)
		}
	})

	t.Run("checksum and missing-file history integrity", func(t *testing.T) {
		env.clearHistory(t)
		runner := env.newRunner(t)
		original := integrationMigration(1, "immutable", "SELECT 1;")
		if err := runner.Up(context.Background(), []catalog.Migration{original}); err != nil {
			t.Fatal(err)
		}
		changed := integrationMigration(1, "immutable", "SELECT 2;")
		if err := runner.Up(context.Background(), []catalog.Migration{changed}); !errors.Is(err, catalog.ErrChecksumMismatch) || !errors.Is(err, ErrHistoryConsistency) {
			t.Fatalf("expected checksum history failure, got %v", err)
		}
		pending := integrationMigration(2, "pending", "SELECT 3;")
		if err := runner.Up(context.Background(), []catalog.Migration{pending}); !errors.Is(err, catalog.ErrMissingMigration) {
			t.Fatalf("expected missing applied file failure, got %v", err)
		}
	})

	t.Run("transaction rollback and lock release on SQL error", func(t *testing.T) {
		env.clearHistory(t)
		runner := env.newRunner(t)
		migration := integrationMigration(1, "rollback", `CREATE TABLE public.b2_atomicity_probe(id integer); INSERT INTO public.b2_atomicity_probe VALUES (1); SELECT 1 / 0;`)
		if err := runner.Up(context.Background(), []catalog.Migration{migration}); !errors.Is(err, ErrMigrationExecution) {
			t.Fatalf("expected migration execution error, got %v", err)
		}
		var tableExists bool
		if err := env.admin.QueryRow(context.Background(), `SELECT to_regclass('public.b2_atomicity_probe') IS NOT NULL`).Scan(&tableExists); err != nil {
			t.Fatal(err)
		}
		if tableExists {
			t.Fatal("failed migration left its DDL behind")
		}
		var historyCount int
		if err := env.admin.QueryRow(context.Background(), `SELECT count(*) FROM public.tele_arch_schema_migrations WHERE version = 1`).Scan(&historyCount); err != nil {
			t.Fatal(err)
		}
		if historyCount != 0 {
			t.Fatal("failed migration unexpectedly wrote history")
		}
		env.assertLockAvailable(t)
	})

	t.Run("two runners serialize through one session advisory lock", func(t *testing.T) {
		env.clearHistory(t)
		first := env.newRunner(t)
		second := env.newRunner(t)
		migration := integrationMigration(1, "serialized", "SELECT pg_sleep(0.5);")
		firstDone := make(chan error, 1)
		go func() { firstDone <- first.Up(context.Background(), []catalog.Migration{migration}) }()

		lockProbe := env.newMigratorConn(t)
		deadline := time.Now().Add(3 * time.Second)
		locked := false
		for time.Now().Before(deadline) {
			var acquired bool
			if err := lockProbe.QueryRow(context.Background(), `SELECT pg_try_advisory_lock($1)`, DefaultAdvisoryLockKey).Scan(&acquired); err != nil {
				t.Fatal(err)
			}
			if !acquired {
				locked = true
				break
			}
			_, _ = lockProbe.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, DefaultAdvisoryLockKey)
			time.Sleep(20 * time.Millisecond)
		}
		if !locked {
			t.Fatal("runner did not hold a session-level advisory lock during SQL execution")
		}

		secondDone := make(chan error, 1)
		go func() { secondDone <- second.Up(context.Background(), []catalog.Migration{migration}) }()
		if err := <-firstDone; err != nil {
			t.Fatalf("first runner: %v", err)
		}
		if err := <-secondDone; err != nil {
			t.Fatalf("second runner: %v", err)
		}
		var count int
		if err := env.admin.QueryRow(context.Background(), `SELECT count(*) FROM public.tele_arch_schema_migrations WHERE version = 1`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("parallel runners inserted %d history rows", count)
		}
		env.assertLockAvailable(t)
	})

	t.Run("panic releases the session advisory lock before propagating", func(t *testing.T) {
		env.clearHistory(t)
		runner := env.newRunner(t)
		func() {
			defer func() {
				if recovered := recover(); recovered == nil {
					t.Fatal("expected test panic to be rethrown")
				}
			}()
			_ = runner.withAdvisoryLock(context.Background(), func() error { panic("test panic") })
		}()
		env.assertLockAvailable(t)
	})

	t.Run("lock acquisition cancellation and execution cancellation release session", func(t *testing.T) {
		env.clearHistory(t)
		blocker := env.newMigratorConn(t)
		if _, err := blocker.Exec(context.Background(), `SELECT pg_advisory_lock($1)`, DefaultAdvisoryLockKey); err != nil {
			t.Fatal(err)
		}
		runner := env.newRunner(t)
		waitCtx, cancelWait := context.WithTimeout(context.Background(), 100*time.Millisecond)
		waitErr := runner.Up(waitCtx, []catalog.Migration{integrationMigration(1, "never", "SELECT 1;")})
		cancelWait()
		if !errors.Is(waitErr, ErrAdvisoryLockAcquisition) {
			t.Fatalf("expected lock acquisition cancellation, got %v", waitErr)
		}
		if _, err := blocker.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, DefaultAdvisoryLockKey); err != nil {
			t.Fatal(err)
		}

		cancelRunner := env.newRunner(t)
		cancelCtx, cancelExecution := context.WithTimeout(context.Background(), 150*time.Millisecond)
		cancelErr := cancelRunner.Up(cancelCtx, []catalog.Migration{integrationMigration(1, "cancelled", "SELECT pg_sleep(5);")})
		cancelExecution()
		if cancelErr == nil {
			t.Fatal("expected the running migration to be cancelled")
		}
		env.assertLockAvailable(t)
	})

	t.Run("Close is idempotent and marks the runner closed", func(t *testing.T) {
		runner := env.newRunner(t)
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		if err := runner.Close(cancelled); err != nil {
			t.Fatalf("Close with cancelled context: %v", err)
		}
		if err := runner.Close(context.Background()); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		if _, _, err := runner.Version(context.Background()); !errors.Is(err, ErrRunnerClosed) {
			t.Fatalf("expected closed-runner error, got %v", err)
		}
	})

	t.Run("history schema and owner are never repaired automatically", func(t *testing.T) {
		env.clearHistory(t)
		if _, err := env.admin.Exec(context.Background(), `CREATE TABLE public.tele_arch_schema_migrations(version integer)`); err != nil {
			t.Fatal(err)
		}
		if _, err := env.admin.Exec(context.Background(), `ALTER TABLE public.tele_arch_schema_migrations OWNER TO tele_arch_migrator`); err != nil {
			t.Fatal(err)
		}
		runner := env.newRunner(t)
		if _, err := runner.Status(context.Background(), nil); !errors.Is(err, ErrIncompatibleHistorySchema) {
			t.Fatalf("expected incompatible history schema error, got %v", err)
		}
		if err := runner.Up(context.Background(), []catalog.Migration{integrationMigration(1, "schema_error", "SELECT 1;")}); !errors.Is(err, ErrIncompatibleHistorySchema) {
			t.Fatalf("expected Up to reject incompatible history, got %v", err)
		}
		env.assertLockAvailable(t)
		env.clearHistory(t)

		if _, err := env.admin.Exec(context.Background(), createHistoryTableSQL); err != nil {
			t.Fatal(err)
		}
		runnerWrongOwner := env.newRunner(t)
		if _, err := runnerWrongOwner.Status(context.Background(), nil); !errors.Is(err, ErrHistoryOwnershipMismatch) {
			t.Fatalf("expected history owner error, got %v", err)
		}
		if err := runnerWrongOwner.Up(context.Background(), []catalog.Migration{integrationMigration(1, "owner_error", "SELECT 1;")}); !errors.Is(err, ErrHistoryOwnershipMismatch) {
			t.Fatalf("expected Up to reject history with wrong owner, got %v", err)
		}
		env.assertLockAvailable(t)
	})
}

func startIntegrationEnvironment(t *testing.T) (*integrationEnvironment, error) {
	t.Helper()
	adminURL := os.Getenv("TELE_ARCH_MIGRATION_TEST_DATABASE_URL")
	var containerID string
	if adminURL == "" {
		if _, err := exec.LookPath("docker"); err != nil {
			return nil, errors.New(errNoPostgresTestServer)
		}
		name := fmt.Sprintf("tele-arch-migration-test-%d", os.Getpid())
		output, err := exec.Command("docker", "run", "--rm", "-d", "--name", name,
			"-e", "POSTGRES_PASSWORD=tele_arch_b2_test_password",
			"-e", "POSTGRES_DB=tele_arch",
			"-p", "127.0.0.1::5432", "postgres:17-alpine").CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("%s: Docker could not start a temporary PostgreSQL container: %w: %s", errNoPostgresTestServer, err, strings.TrimSpace(string(output)))
		}
		containerID = strings.TrimSpace(string(output))
		portOutput, err := exec.Command("docker", "port", containerID, "5432/tcp").CombinedOutput()
		if err != nil {
			_ = exec.Command("docker", "rm", "-f", containerID).Run()
			return nil, fmt.Errorf("%s: Docker could not expose the temporary PostgreSQL port: %w: %s", errNoPostgresTestServer, err, strings.TrimSpace(string(portOutput)))
		}
		_, port, err := net.SplitHostPort(strings.TrimSpace(strings.Split(string(portOutput), "\n")[0]))
		if err != nil {
			_ = exec.Command("docker", "rm", "-f", containerID).Run()
			return nil, fmt.Errorf("%s: could not parse temporary PostgreSQL port: %w", errNoPostgresTestServer, err)
		}
		adminURL = "postgres://postgres:tele_arch_b2_test_password@127.0.0.1:" + port + "/tele_arch?sslmode=disable"
	}

	parsed, err := url.Parse(adminURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		if containerID != "" {
			_ = exec.Command("docker", "rm", "-f", containerID).Run()
		}
		return nil, fmt.Errorf("TELE_ARCH_MIGRATION_TEST_DATABASE_URL must be a PostgreSQL URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var admin *pgx.Conn
	for {
		admin, err = pgx.Connect(ctx, adminURL)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			if containerID != "" {
				_ = exec.Command("docker", "rm", "-f", containerID).Run()
			}
			return nil, fmt.Errorf("connect to isolated PostgreSQL test database: %w", err)
		}
		time.Sleep(300 * time.Millisecond)
	}

	var database string
	var isSuperuser bool
	if err := admin.QueryRow(ctx, `SELECT current_database(), rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&database, &isSuperuser); err != nil {
		_ = admin.Close(context.Background())
		return nil, fmt.Errorf("verify PostgreSQL test administrator: %w", err)
	}
	if database != "tele_arch" || !isSuperuser {
		_ = admin.Close(context.Background())
		return nil, fmt.Errorf("test URL must connect as a PostgreSQL superuser to the isolated tele_arch database")
	}
	var roleExists, ownerRoleExists, historyExists bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, testMigratorRole).Scan(&roleExists); err != nil {
		_ = admin.Close(context.Background())
		return nil, err
	}
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'user_owner')`).Scan(&ownerRoleExists); err != nil {
		_ = admin.Close(context.Background())
		return nil, err
	}
	if err := admin.QueryRow(ctx, `SELECT to_regclass('public.tele_arch_schema_migrations') IS NOT NULL`).Scan(&historyExists); err != nil {
		_ = admin.Close(context.Background())
		return nil, err
	}
	if roleExists || ownerRoleExists || historyExists {
		_ = admin.Close(context.Background())
		return nil, fmt.Errorf("test database is not isolated: migration role, user_owner role, or history table already exists")
	}
	passwordBytes := make([]byte, 24)
	if _, err := rand.Read(passwordBytes); err != nil {
		_ = admin.Close(context.Background())
		return nil, fmt.Errorf("generate temporary test-role password: %w", err)
	}
	password := hex.EncodeToString(passwordBytes)
	if _, err := admin.Exec(ctx, `CREATE ROLE tele_arch_migrator LOGIN PASSWORD '`+password+`' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOINHERIT`); err != nil {
		_ = admin.Close(context.Background())
		return nil, fmt.Errorf("create least-privilege migration test role: %w", err)
	}
	if _, err := admin.Exec(ctx, `GRANT CONNECT ON DATABASE tele_arch TO tele_arch_migrator`); err != nil {
		_, _ = admin.Exec(context.Background(), `DROP ROLE tele_arch_migrator`)
		_ = admin.Close(context.Background())
		return nil, err
	}
	if _, err := admin.Exec(ctx, `GRANT USAGE, CREATE ON SCHEMA public TO tele_arch_migrator`); err != nil {
		_, _ = admin.Exec(context.Background(), `DROP ROLE tele_arch_migrator`)
		_ = admin.Close(context.Background())
		return nil, err
	}
	migratorURL := *parsed
	migratorURL.User = url.UserPassword(testMigratorRole, password)
	return &integrationEnvironment{adminURL: adminURL, migratorURL: migratorURL.String(), admin: admin, containerID: containerID}, nil
}

func (env *integrationEnvironment) cleanup() {
	if env.admin != nil && !env.admin.IsClosed() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = env.admin.Exec(ctx, `DROP TABLE IF EXISTS public.b2_atomicity_probe`)
		_, _ = env.admin.Exec(ctx, `DROP TABLE IF EXISTS public.b2_local_role_probe`)
		_, _ = env.admin.Exec(ctx, `DROP TABLE IF EXISTS public.tele_arch_schema_migrations`)
		_, _ = env.admin.Exec(ctx, `DROP ROLE IF EXISTS tele_arch_migrator`)
		_, _ = env.admin.Exec(ctx, `DROP ROLE IF EXISTS user_owner`)
		cancel()
		_ = env.admin.Close(context.Background())
	}
	if env.containerID != "" {
		_ = exec.Command("docker", "rm", "-f", env.containerID).Run()
	}
}

func (env *integrationEnvironment) newRunner(t *testing.T) *Runner {
	t.Helper()
	conn := env.newMigratorConn(t)
	runner, err := NewRunner(context.Background(), conn, DefaultConfig())
	if err != nil {
		_ = conn.Close(context.Background())
		t.Fatalf("NewRunner: %v", err)
	}
	t.Cleanup(func() { _ = runner.Close(context.Background()) })
	return runner
}

func (env *integrationEnvironment) newMigratorConn(t *testing.T) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), env.migratorURL)
	if err != nil {
		t.Fatalf("connect as migration role: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func (env *integrationEnvironment) clearHistory(t *testing.T) {
	t.Helper()
	if _, err := env.admin.Exec(context.Background(), `DROP TABLE IF EXISTS public.tele_arch_schema_migrations`); err != nil {
		t.Fatalf("drop test history table: %v", err)
	}
	if _, err := env.admin.Exec(context.Background(), `DROP TABLE IF EXISTS public.b2_atomicity_probe`); err != nil {
		t.Fatalf("drop test probe table: %v", err)
	}
	if _, err := env.admin.Exec(context.Background(), `DROP TABLE IF EXISTS public.b2_local_role_probe`); err != nil {
		t.Fatalf("drop transaction-local role probe table: %v", err)
	}
}

func (env *integrationEnvironment) assertLockAvailable(t *testing.T) {
	t.Helper()
	conn := env.newMigratorConn(t)
	var acquired bool
	if err := conn.QueryRow(context.Background(), `SELECT pg_try_advisory_lock($1)`, DefaultAdvisoryLockKey).Scan(&acquired); err != nil {
		t.Fatalf("probe advisory lock availability: %v", err)
	}
	if !acquired {
		t.Fatal("session-level advisory lock remained held after Up returned")
	}
	if _, err := conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, DefaultAdvisoryLockKey); err != nil {
		t.Fatalf("release test advisory lock: %v", err)
	}
}

func (env *integrationEnvironment) adminURLToDatabase(database string) string {
	parsed, err := url.Parse(env.adminURL)
	if err != nil {
		return ""
	}
	parsed.Path = "/" + database
	return parsed.String()
}

func integrationMigration(version int64, name, sql string) catalog.Migration {
	sum := sha256.Sum256([]byte(sql))
	return catalog.Migration{
		Version:  version,
		Name:     name,
		Filename: fmt.Sprintf("%06d_%s.up.sql", version, name),
		SQL:      sql,
		Checksum: hex.EncodeToString(sum[:]),
	}
}
