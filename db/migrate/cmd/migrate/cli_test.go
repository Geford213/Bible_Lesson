package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/db/migrate/catalog"
	"github.com/Quantum103/Tele_arch/db/migrate/postgres"
	"github.com/jackc/pgx/v5"
)

const testDatabaseURL = "postgres://tele_arch_migrator:unit-test-secret@127.0.0.1:5432/tele_arch?sslmode=disable"

func TestDatabaseURLFromInlineEnvironment(t *testing.T) {
	lookup := mapLookup(map[string]string{databaseURLEnv: testDatabaseURL})
	got, err := databaseURLFromEnvironment(lookup, nil)
	if err != nil {
		t.Fatalf("databaseURLFromEnvironment: %v", err)
	}
	if got != testDatabaseURL {
		t.Fatalf("database URL mismatch")
	}
}

func TestDatabaseURLFromSecretFile(t *testing.T) {
	secretPath := filepath.Join(t.TempDir(), "migration-url")
	if err := os.WriteFile(secretPath, []byte(testDatabaseURL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lookup := mapLookup(map[string]string{databaseURLFileEnv: secretPath})
	got, err := databaseURLFromEnvironment(lookup, os.ReadFile)
	if err != nil {
		t.Fatalf("databaseURLFromEnvironment: %v", err)
	}
	if got != testDatabaseURL {
		t.Fatalf("database URL file content was not trimmed correctly")
	}
}

func TestDatabaseURLConfigurationRejectsMissingAndConflictingSources(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{name: "missing sources", env: map[string]string{"DATABASE_URL": testDatabaseURL}},
		{name: "both sources", env: map[string]string{databaseURLEnv: testDatabaseURL, databaseURLFileEnv: "/secret/file"}},
		{name: "empty inline URL", env: map[string]string{databaseURLEnv: "  "}},
		{name: "empty secret file path", env: map[string]string{databaseURLFileEnv: "  "}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := databaseURLFromEnvironment(mapLookup(test.env), os.ReadFile)
			if err == nil {
				t.Fatal("expected configuration error")
			}
			if strings.Contains(err.Error(), "unit-test-secret") || strings.Contains(err.Error(), testDatabaseURL) {
				t.Fatalf("configuration error leaked a secret: %v", err)
			}
		})
	}
}

func TestDatabaseURLFileReadErrorDoesNotExposeURL(t *testing.T) {
	lookup := mapLookup(map[string]string{databaseURLFileEnv: "/not/a/real/file"})
	_, err := databaseURLFromEnvironment(lookup, func(string) ([]byte, error) {
		return nil, errors.New("permission denied")
	})
	if err == nil || strings.Contains(err.Error(), "unit-test-secret") {
		t.Fatalf("expected safe file read error, got %v", err)
	}
}

func TestValidateDatabaseURLEnforcesMigrationIdentity(t *testing.T) {
	valid := []string{
		"postgres://tele_arch_migrator@localhost/tele_arch",
		"postgresql://tele_arch_migrator:password@localhost/tele_arch?sslmode=require",
	}
	for _, value := range valid {
		if err := validateDatabaseURL(value); err != nil {
			t.Errorf("valid URL rejected: %v", err)
		}
	}
	invalid := []string{
		"postgres://runtime_user:secret@localhost/tele_arch",
		"postgres://tele_arch_migrator:secret@localhost/other",
		"mysql://tele_arch_migrator:secret@localhost/tele_arch",
		"not-a-url-with-password=secret",
	}
	for _, value := range invalid {
		if err := validateDatabaseURL(value); err == nil {
			t.Errorf("invalid URL was accepted: %q", value)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("validation error leaked credentials: %v", err)
		}
	}
}

func TestParseArgumentsAndUnknownCommand(t *testing.T) {
	options, err := parseArguments([]string{"up", "--migrations-dir", "/tmp/sql"})
	if err != nil {
		t.Fatalf("parseArguments: %v", err)
	}
	if options.command != "up" || options.migrationsDir != "/tmp/sql" {
		t.Fatalf("unexpected options: %#v", options)
	}
	options, err = parseArguments([]string{"--migrations-dir=/tmp/sql", "status"})
	if err != nil || options.command != "status" || options.migrationsDir != "/tmp/sql" {
		t.Fatalf("flag before command parse = %#v, %v", options, err)
	}
	if _, err := parseArguments([]string{"rollback"}); err == nil {
		t.Fatal("unknown command was accepted")
	}
	if _, err := parseArguments([]string{"up", "--unknown"}); err == nil {
		t.Fatal("unknown option was accepted")
	}
	if _, err := parseArguments(nil); err == nil {
		t.Fatal("missing command was accepted")
	}
}

func TestRunCLICommandsWithoutRealPostgreSQL(t *testing.T) {
	migrationsDir := t.TempDir()
	migrationSQL := "SELECT 1;\n"
	if err := os.WriteFile(filepath.Join(migrationsDir, "000001_initial_schema.up.sql"), []byte(migrationSQL), 0o600); err != nil {
		t.Fatal(err)
	}

	appliedAt := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)
	applied := catalog.Migration{
		Version: 1, Name: "initial_schema", Filename: "000001_initial_schema.up.sql",
		SQL: migrationSQL, Checksum: catalog.Checksum(migrationSQL),
	}
	stub := &stubRunner{
		statuses: []catalog.MigrationStatus{
			{Migration: applied, Applied: true, AppliedAt: &appliedAt, ExecutionDuration: 5 * time.Millisecond},
			{Migration: catalog.Migration{Version: 2, Name: "pending_schema", Filename: "000002_pending_schema.up.sql"}},
		},
		version: 1,
		found:   true,
	}
	deps := testDependencies(stub)

	var stdout, stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{"up", "--migrations-dir", migrationsDir}, &stdout, &stderr, deps); code != exitOK {
		t.Fatalf("up exit code=%d stderr=%s", code, stderr.String())
	}
	if stub.upCalls != 1 || len(stub.lastMigrations) != 1 || stub.lastMigrations[0].Version != 1 {
		t.Fatalf("up did not pass the discovered catalog to the runner: %#v", stub)
	}
	if stub.closeCalls != 1 {
		t.Fatalf("runner Close calls after up = %d, want 1", stub.closeCalls)
	}
	if !strings.Contains(stdout.String(), "Migration run completed") {
		t.Fatalf("unexpected up output: %s", stdout.String())
	}

	stub.closeCalls = 0
	stdout.Reset()
	stderr.Reset()
	if code := runCLI(context.Background(), []string{"status", "--migrations-dir", migrationsDir}, &stdout, &stderr, deps); code != exitOK {
		t.Fatalf("status exit code=%d stderr=%s", code, stderr.String())
	}
	if stub.statusCalls != 1 || !strings.Contains(stdout.String(), "APPLIED") || !strings.Contains(stdout.String(), "PENDING") {
		t.Fatalf("status output/runner call incorrect: %s", stdout.String())
	}
	if stub.closeCalls != 1 {
		t.Fatalf("runner Close calls after status = %d, want 1", stub.closeCalls)
	}

	stub.closeCalls = 0
	stdout.Reset()
	stderr.Reset()
	if code := runCLI(context.Background(), []string{"version", "--migrations-dir", filepath.Join(migrationsDir, "does-not-exist")}, &stdout, &stderr, deps); code != exitOK {
		t.Fatalf("version exit code=%d stderr=%s", code, stderr.String())
	}
	if stub.versionCalls != 1 || !strings.Contains(stdout.String(), "000001") {
		t.Fatalf("version output/runner call incorrect: %s", stdout.String())
	}
	if stub.closeCalls != 1 {
		t.Fatalf("runner Close calls after version = %d, want 1", stub.closeCalls)
	}
}

func TestRunCLIVersionWithoutAppliedMigrations(t *testing.T) {
	stub := &stubRunner{found: false}
	deps := testDependencies(stub)
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"version"}, &stdout, &stderr, deps)
	if code != exitOK || !strings.Contains(stdout.String(), "No migrations have been applied") {
		t.Fatalf("unexpected no-version result: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunCLIConnectionFailureDoesNotLeakDSNOrPassword(t *testing.T) {
	deps := testDependencies(&stubRunner{})
	deps.connect = func(context.Context, string) (*pgx.Conn, error) {
		return nil, fmt.Errorf("simulated failure includes %s", testDatabaseURL)
	}
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"version"}, &stdout, &stderr, deps)
	if code != exitFailure {
		t.Fatalf("exit code=%d, want %d", code, exitFailure)
	}
	if strings.Contains(stderr.String(), "unit-test-secret") || strings.Contains(stderr.String(), testDatabaseURL) {
		t.Fatalf("connection error leaked DSN: %s", stderr.String())
	}
}

func TestRunCLIPropagatesRunnerErrorsAndClosesRunner(t *testing.T) {
	stub := &stubRunner{upErr: errors.New("migration failed")}
	deps := testDependencies(stub)
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"up", "--migrations-dir", t.TempDir()}, &stdout, &stderr, deps)
	if code != exitFailure {
		t.Fatalf("exit code=%d, want %d", code, exitFailure)
	}
	if stub.closeCalls != 1 {
		t.Fatalf("runner was not closed after failure: %d", stub.closeCalls)
	}
}

func TestRunCLIRejectsUnknownCommandBeforeReadingSecrets(t *testing.T) {
	deps := testDependencies(&stubRunner{})
	deps.lookupEnv = func(string) (string, bool) { return "", false }
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"rollback"}, &stdout, &stderr, deps)
	if code != exitUsage || !strings.Contains(stderr.String(), "unknown command") {
		t.Fatalf("unexpected unknown command result: %d %q", code, stderr.String())
	}
}

func mapLookup(values map[string]string) envLookup {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func testDependencies(runner *stubRunner) cliDependencies {
	return cliDependencies{
		lookupEnv: mapLookup(map[string]string{databaseURLEnv: testDatabaseURL}),
		readFile:  os.ReadFile,
		connect: func(_ context.Context, dsn string) (*pgx.Conn, error) {
			if dsn != testDatabaseURL {
				return nil, errors.New("unexpected database URL")
			}
			return nil, nil
		},
		newRunner: func(_ context.Context, _ *pgx.Conn, cfg postgres.Config) (postgres.MigrationRunner, error) {
			if cfg.ExpectedDatabase != "tele_arch" || cfg.ExpectedRole != "tele_arch_migrator" {
				return nil, errors.New("unsafe runner config")
			}
			return runner, nil
		},
	}
}

type stubRunner struct {
	upCalls       int
	statusCalls   int
	versionCalls  int
	closeCalls    int
	lastMigrations []catalog.Migration
	statuses      []catalog.MigrationStatus
	version       int64
	found         bool
	upErr         error
}

func (r *stubRunner) Up(_ context.Context, migrations []catalog.Migration) error {
	r.upCalls++
	r.lastMigrations = append([]catalog.Migration(nil), migrations...)
	return r.upErr
}

func (r *stubRunner) Status(context.Context, []catalog.Migration) ([]catalog.MigrationStatus, error) {
	r.statusCalls++
	return r.statuses, nil
}

func (r *stubRunner) Version(context.Context) (int64, bool, error) {
	r.versionCalls++
	return r.version, r.found, nil
}

func (r *stubRunner) Close(context.Context) error {
	r.closeCalls++
	return nil
}
