package postgres

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/db/migrate/catalog"
)

func TestNormalizeConfigUsesFixedIdentityAndSafeDefaults(t *testing.T) {
	cfg, err := normalizeConfig(Config{})
	if err != nil {
		t.Fatalf("normalizeConfig returned error: %v", err)
	}
	defaults := DefaultConfig()
	if cfg.ExpectedDatabase != defaults.ExpectedDatabase || cfg.ExpectedRole != defaults.ExpectedRole {
		t.Fatalf("unexpected identity defaults: %#v", cfg)
	}
	if cfg.AdvisoryLockKey != DefaultAdvisoryLockKey || cfg.LockPollInterval != defaults.LockPollInterval {
		t.Fatalf("unexpected lock defaults: %#v", cfg)
	}

	if _, err := normalizeConfig(Config{ExpectedRole: "postgres"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected fixed-role config error, got %v", err)
	}
	if _, err := normalizeConfig(Config{ExpectedDatabase: "other"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected fixed-database config error, got %v", err)
	}
	if _, err := normalizeConfig(Config{LockPollInterval: -1}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected invalid polling interval error, got %v", err)
	}
}

func TestCatalogHistoryValidationIsUsedAsSingleSourceOfTruth(t *testing.T) {
	migration := unitMigration(1, "first", "SELECT 1;")
	applied := catalog.AppliedMigration{Version: 1, Name: "first", Checksum: migration.Checksum}

	if err := catalog.ValidateHistory([]catalog.Migration{migration}, []catalog.AppliedMigration{applied}); err != nil {
		t.Fatalf("expected matching history, got %v", err)
	}
	if err := catalog.ValidateHistory(nil, []catalog.AppliedMigration{applied}); !errors.Is(err, catalog.ErrMissingMigration) {
		t.Fatalf("expected missing migration error, got %v", err)
	}
	changedName := applied
	changedName.Name = "changed"
	if err := catalog.ValidateHistory([]catalog.Migration{migration}, []catalog.AppliedMigration{changedName}); !errors.Is(err, catalog.ErrHistoryNameMismatch) {
		t.Fatalf("expected name mismatch, got %v", err)
	}
	changedChecksum := applied
	changedChecksum.Checksum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := catalog.ValidateHistory([]catalog.Migration{migration}, []catalog.AppliedMigration{changedChecksum}); !errors.Is(err, catalog.ErrChecksumMismatch) {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}
	if err := catalog.ValidateHistory([]catalog.Migration{migration}, []catalog.AppliedMigration{applied, applied}); !errors.Is(err, catalog.ErrDuplicateAppliedVersion) {
		t.Fatalf("expected duplicate applied version, got %v", err)
	}
}

func TestCatalogCalculateStatusSortsAndMapsHistory(t *testing.T) {
	first := unitMigration(1, "first", "SELECT 1;")
	second := unitMigration(2, "second", "SELECT 2;")
	appliedAt := testTime()
	statuses, err := catalog.CalculateStatus(
		[]catalog.Migration{second, first},
		[]catalog.AppliedMigration{{Version: 1, Name: first.Name, Checksum: first.Checksum, AppliedAt: appliedAt, ExecutionDuration: 17}},
	)
	if err != nil {
		t.Fatalf("CalculateStatus returned error: %v", err)
	}
	if len(statuses) != 2 || statuses[0].Version != 1 || statuses[1].Version != 2 {
		t.Fatalf("statuses are not sorted: %#v", statuses)
	}
	if !statuses[0].Applied || statuses[0].AppliedAt == nil || statuses[0].ExecutionDuration != 17 {
		t.Fatalf("applied status was not hydrated: %#v", statuses[0])
	}
	if statuses[1].Applied || statuses[1].AppliedAt != nil || statuses[1].ExecutionDuration != 0 {
		t.Fatalf("pending status has applied metadata: %#v", statuses[1])
	}
}

func TestValidateMigrationsUsesCatalogFilenameAndChecksum(t *testing.T) {
	migration := unitMigration(1, "first", "SELECT 1;")
	if _, err := validateMigrations([]catalog.Migration{migration}); err != nil {
		t.Fatalf("valid catalog migration rejected: %v", err)
	}

	badChecksum := migration
	badChecksum.Checksum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := validateMigrations([]catalog.Migration{badChecksum}); !errors.Is(err, ErrHistoryConsistency) {
		t.Fatalf("expected checksum consistency error, got %v", err)
	}

	badFilename := migration
	badFilename.Filename = "000002_first.up.sql"
	if _, err := validateMigrations([]catalog.Migration{badFilename}); !errors.Is(err, ErrHistoryConsistency) {
		t.Fatalf("expected filename consistency error, got %v", err)
	}
}

func TestValidateTransactionalSQLRejectsUnsafeStatements(t *testing.T) {
	unsafe := []string{
		"BEGIN; SELECT 1;",
		"COMMIT;",
		"SAVEPOINT x;",
		"CREATE DATABASE other;",
		"DROP TABLESPACE fastspace;",
		"DROP OWNED BY tele_arch_migrator;",
		"REASSIGN OWNED BY tele_arch_migrator TO other_role;",
		"VACUUM;",
		"ALTER SYSTEM SET work_mem = '1MB';",
		"CREATE INDEX CONCURRENTLY idx ON sample(id);",
		"DROP INDEX CONCURRENTLY idx;",
		"REINDEX INDEX CONCURRENTLY idx;",
		"REFRESH MATERIALIZED VIEW CONCURRENTLY sample_view;",
		"DISCARD ALL;",
		"CHECKPOINT;",
		"CREATE SUBSCRIPTION test_sub CONNECTION 'x' PUBLICATION test_pub;",
		"SET ROLE postgres;",
		"SET SESSION ROLE user_owner;",
		"SET SESSION AUTHORIZATION postgres;",
		"SET LOCAL SESSION AUTHORIZATION postgres;",
		"RESET SESSION AUTHORIZATION;",
		"SET LOCAL ROLE postgres;",
		"SET LOCAL ROLE user_system;",
		"UPDATE public.tele_arch_schema_migrations SET checksum = 'x';",
	}
	for _, sql := range unsafe {
		t.Run(sql, func(t *testing.T) {
			if err := validateTransactionalSQL(sql); !errors.Is(err, ErrUnsupportedMigrationSQL) {
				t.Fatalf("expected unsupported SQL error, got %v", err)
			}
		})
	}
}

func TestValidateTransactionalSQLAllowsApprovedLocalOwnerRoles(t *testing.T) {
	roles := []string{
		"auth_owner",
		"user_owner",
		"lessons_owner",
		"platform_owner",
		"platform_context_verifier",
		"platform_audit_writer",
	}
	for _, role := range roles {
		sql := "SET LOCAL ROLE " + role + "; RESET ROLE;"
		if err := validateTransactionalSQL(sql); err != nil {
			t.Errorf("approved transaction-local role switch rejected (%q): %v", sql, err)
		}
	}
}

func TestValidateTransactionalSQLIgnoresStringsCommentsAndDollarBodies(t *testing.T) {
	statements := []string{
		`SELECT 'COMMIT; CREATE DATABASE bad';`,
		"-- COMMIT;\nSELECT 1;",
		`/* BEGIN; /* VACUUM; */ */ SELECT 1;`,
		`DO $body$ BEGIN RAISE NOTICE 'COMMIT'; END $body$;`,
		`CREATE FUNCTION example() RETURNS void LANGUAGE plpgsql AS $fn$ BEGIN PERFORM 1; END $fn$;`,
		`SELECT E'escaped\\\' text';`,
	}
	for _, sql := range statements {
		if err := validateTransactionalSQL(sql); err != nil {
			t.Errorf("valid transactional SQL rejected (%q): %v", sql, err)
		}
	}
}

func unitMigration(version int64, name, sql string) catalog.Migration {
	return catalog.Migration{
		Version:  version,
		Name:     name,
		Filename: fmt.Sprintf("%06d_%s.up.sql", version, name),
		SQL:      sql,
		Checksum: catalog.Checksum(sql),
	}
}

func testTime() time.Time { return time.Unix(1, 0).UTC() }
