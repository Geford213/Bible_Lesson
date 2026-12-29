package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseFilename(t *testing.T) {
	tests := []struct {
		name        string
		filename    string
		wantVersion int64
		wantName    string
		wantErr     bool
	}{
		{name: "valid", filename: "000001_create_platform_schema.up.sql", wantVersion: 1, wantName: "create_platform_schema"},
		{name: "valid with digits", filename: "123456_add_v2_column.up.sql", wantVersion: 123456, wantName: "add_v2_column"},
		{name: "zero version", filename: "000000_init.up.sql", wantErr: true},
		{name: "seven digit version", filename: "1000000_init.up.sql", wantErr: true},
		{name: "overflow attempt", filename: "999999999999999999999_init.up.sql", wantErr: true},
		{name: "empty name", filename: "000001_.up.sql", wantErr: true},
		{name: "no separator", filename: "000001init.up.sql", wantErr: true},
		{name: "wrong suffix down", filename: "000001_init.down.sql", wantErr: true},
		{name: "wrong suffix missing up", filename: "000001_init.sql", wantErr: true},
		{name: "non-numeric version", filename: "abcdef_init.up.sql", wantErr: true},
		{name: "extra suffix", filename: "000001_init.up.sql.bak", wantErr: true},
		{name: "uppercase name", filename: "000001_Create_init.up.sql", wantErr: true},
		{name: "hyphen", filename: "000001_create-init.up.sql", wantErr: true},
		{name: "spaces", filename: "000001_create init.up.sql", wantErr: true},
		{name: "double underscore", filename: "000001_create__init.up.sql", wantErr: true},
		{name: "trailing underscore", filename: "000001_create_.up.sql", wantErr: true},
		{name: "non ascii digit", filename: "٠٠٠٠٠١_init.up.sql", wantErr: true},
		{name: "path is not a filename", filename: "dir/000001_init.up.sql", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version, name, err := ParseFilename(tt.filename)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidFilename) {
					t.Fatalf("ParseFilename() error = %v, want ErrInvalidFilename", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseFilename() unexpected error: %v", err)
			}
			if version != tt.wantVersion || name != tt.wantName {
				t.Fatalf("ParseFilename() = (%d, %q), want (%d, %q)", version, name, tt.wantVersion, tt.wantName)
			}
		})
	}
}

func TestChecksum(t *testing.T) {
	sql := "SELECT 1;\n"
	want := sha256.Sum256([]byte(sql))
	if got := Checksum(sql); got != hex.EncodeToString(want[:]) {
		t.Fatalf("Checksum() = %q, want %q", got, hex.EncodeToString(want[:]))
	}
	if got := Checksum(sql); len(got) != 64 || strings.ToLower(got) != got {
		t.Fatalf("Checksum() = %q, want 64 lowercase hex characters", got)
	}
	if Checksum("SELECT 1;") == Checksum("SELECT 1; ") {
		t.Fatal("Checksum() did not change after adding a space")
	}
	if Checksum("SELECT 1;\n") == Checksum("SELECT 1;\r\n") {
		t.Fatal("Checksum() did not change after changing line endings")
	}
}

func TestLoadDirOrdersAndIgnoresNonSQLAndSubdirectories(t *testing.T) {
	dir := t.TempDir()
	writeMigration(t, dir, "000010_tenth.up.sql", "SELECT 10;")
	writeMigration(t, dir, "000002_second.up.sql", "SELECT 2;")
	writeMigration(t, dir, "000001_first.up.sql", "SELECT 1;")
	if err := os.WriteFile(filepath.Join(dir, "README.txt"), []byte("not SQL"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "000003_nested.up.sql"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "000003_nested.up.sql", "nested.sql"), []byte("VACUUM;"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir() error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("LoadDir() returned %d migrations, want 3", len(got))
	}
	wantVersions := []int64{1, 2, 10}
	for i, version := range wantVersions {
		if got[i].Version != version {
			t.Errorf("migration[%d].Version = %d, want %d", i, got[i].Version, version)
		}
		if got[i].Checksum != Checksum(got[i].SQL) {
			t.Errorf("migration[%d] checksum does not match exact SQL", i)
		}
	}
}

func TestLoadDirEmptyDirectory(t *testing.T) {
	got, err := LoadDir(t.TempDir())
	if err != nil {
		t.Fatalf("LoadDir() error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("LoadDir() = %v, want empty catalog", got)
	}
}

func TestLoadDirMissingDirectory(t *testing.T) {
	_, err := LoadDir(filepath.Join(t.TempDir(), "missing"))
	if err == nil {
		t.Fatal("LoadDir() error = nil, want missing-directory error")
	}
}

func TestLoadDirRejectsDuplicateVersions(t *testing.T) {
	dir := t.TempDir()
	writeMigration(t, dir, "000001_first.up.sql", "SELECT 1;")
	writeMigration(t, dir, "000001_second.up.sql", "SELECT 2;")
	got, err := LoadDir(dir)
	if !errors.Is(err, ErrDuplicateVersion) {
		t.Fatalf("LoadDir() error = %v, want ErrDuplicateVersion", err)
	}
	if got != nil {
		t.Fatalf("LoadDir() returned partial catalog %v on error", got)
	}
}

func TestLoadDirRejectsMalformedSQLFilenames(t *testing.T) {
	dir := t.TempDir()
	writeMigration(t, dir, "not-a-migration.SQL", "SELECT 1;")
	got, err := LoadDir(dir)
	if !errors.Is(err, ErrInvalidFilename) {
		t.Fatalf("LoadDir() error = %v, want ErrInvalidFilename", err)
	}
	if got != nil {
		t.Fatalf("LoadDir() returned partial catalog %v on error", got)
	}
}

func TestLoadDirRejectsInvalidContent(t *testing.T) {
	tests := []struct {
		name    string
		content []byte
		wantErr error
	}{
		{name: "invalid UTF-8", content: []byte{0xff, 0xfe}, wantErr: ErrMalformedMigration},
		{name: "NUL byte", content: []byte("SELECT 1;\x00"), wantErr: ErrMalformedMigration},
		{name: "empty", content: []byte(" \n\t\r"), wantErr: ErrEmptyMigration},
		{name: "comments only", content: []byte("-- hello\n/* outer /* nested */ done */"), wantErr: ErrEmptyMigration},
		{name: "unterminated string", content: []byte("SELECT 'not closed"), wantErr: ErrMalformedMigration},
		{name: "unterminated quoted identifier", content: []byte("SELECT \"not closed"), wantErr: ErrMalformedMigration},
		{name: "unterminated block comment", content: []byte("SELECT 1; /* not closed"), wantErr: ErrMalformedMigration},
		{name: "unterminated dollar string", content: []byte("DO $body$ BEGIN NULL; END;"), wantErr: ErrMalformedMigration},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "000001_test.up.sql"), tt.content, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := LoadDir(dir)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("LoadDir() error = %v, want %v", err, tt.wantErr)
			}
			if got != nil {
				t.Fatalf("LoadDir() returned partial catalog %v on error", got)
			}
		})
	}
}

func TestLoadDirRejectsSemicolonOnlyMigration(t *testing.T) {
	dir := t.TempDir()
	writeMigration(t, dir, "000001_empty.up.sql", "; ; ;")
	_, err := LoadDir(dir)
	if !errors.Is(err, ErrEmptyMigration) {
		t.Fatalf("LoadDir() error = %v, want ErrEmptyMigration", err)
	}
}

func TestLoadDirRejectsNonTransactionalStatements(t *testing.T) {
	statements := []string{
		"BEGIN;", "COMMIT;", "ROLLBACK;", "SAVEPOINT checkpoint;", "RELEASE SAVEPOINT checkpoint;",
		"START TRANSACTION;", "END;", "ABORT;", "CREATE DATABASE test;", "DROP DATABASE test;",
		"CREATE TABLESPACE fastspace LOCATION '/tmp';", "DROP TABLESPACE fastspace;", "VACUUM;",
		"ALTER SYSTEM SET work_mem = '1MB';", "CREATE INDEX CONCURRENTLY idx ON items (id);",
		"CREATE UNIQUE INDEX CONCURRENTLY idx ON items (id);", "CREATE UNIQUE NULLS NOT DISTINCT INDEX CONCURRENTLY idx ON items (id);", "DROP INDEX CONCURRENTLY idx;",
		"REINDEX INDEX CONCURRENTLY idx;", "REINDEX TABLE CONCURRENTLY items;", "REINDEX (CONCURRENTLY true) INDEX idx;",
		"REFRESH MATERIALIZED VIEW CONCURRENTLY summary;",
	}
	for _, sql := range statements {
		t.Run(strings.ReplaceAll(strings.ToLower(sql), " ", "_"), func(t *testing.T) {
			dir := t.TempDir()
			writeMigration(t, dir, "000001_forbidden.up.sql", sql)
			_, err := LoadDir(dir)
			if !errors.Is(err, ErrNonTransactionalMigration) {
				t.Fatalf("LoadDir(%q) error = %v, want ErrNonTransactionalMigration", sql, err)
			}
		})
	}
}

func TestLoadDirAllowsTransactionLocalRoleSwitch(t *testing.T) {
	dir := t.TempDir()
	sql := "SET LOCAL ROLE user_owner;\nALTER TABLE \"user\".students ADD COLUMN migration_probe integer;\nRESET ROLE;"
	writeMigration(t, dir, "000001_local_role.up.sql", sql)
	if _, err := LoadDir(dir); err != nil {
		t.Fatalf("LoadDir() rejected transaction-local role switching: %v", err)
	}
}

func TestLoadDirDoesNotTreatCommentsStringsOrQuotedIdentifiersAsCommands(t *testing.T) {
	dir := t.TempDir()
	sql := `-- BEGIN; COMMIT; VACUUM;
/* CREATE DATABASE ignored; /* DROP TABLESPACE ignored; */ still comment */
SELECT 'BEGIN; VACUUM; CREATE DATABASE x;';
SELECT E'escaped \' COMMIT; still literal';
SELECT $$ROLLBACK; CREATE INDEX CONCURRENTLY hidden$$;
SELECT $body$SAVEPOINT hidden; REFRESH MATERIALIZED VIEW CONCURRENTLY hidden$body$;
SELECT "VACUUM", "BEGIN", "CONCURRENTLY" FROM "COMMIT";`
	writeMigration(t, dir, "000001_literals.up.sql", sql)
	if _, err := LoadDir(dir); err != nil {
		t.Fatalf("LoadDir() rejected command-like text in comments/literals/identifiers: %v", err)
	}
}

func TestLoadDirAllowsNestedCommentsAndIgnoresNonSQL(t *testing.T) {
	dir := t.TempDir()
	writeMigration(t, dir, "000001_ok.up.sql", "/* outer /* nested */ end */ SELECT 1;")
	if err := os.WriteFile(filepath.Join(dir, "ignored.md"), []byte("not sql"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadDir(dir); err != nil || len(got) != 1 {
		t.Fatalf("LoadDir() = (%v, %v), want one migration and nil error", got, err)
	}
}

func TestValidateHistory(t *testing.T) {
	base := Migration{Version: 1, Name: "first", Filename: "000001_first.up.sql", SQL: "SELECT 1;", Checksum: Checksum("SELECT 1;")}
	tests := []struct {
		name       string
		migrations []Migration
		applied    []AppliedMigration
		wantErr    error
	}{
		{name: "valid", migrations: []Migration{base}, applied: []AppliedMigration{{Version: 1, Name: "first", Checksum: base.Checksum}}},
		{name: "missing migration", migrations: nil, applied: []AppliedMigration{{Version: 1, Name: "first", Checksum: base.Checksum}}, wantErr: ErrMissingMigration},
		{name: "name mismatch", migrations: []Migration{base}, applied: []AppliedMigration{{Version: 1, Name: "renamed", Checksum: base.Checksum}}, wantErr: ErrHistoryNameMismatch},
		{name: "checksum mismatch", migrations: []Migration{base}, applied: []AppliedMigration{{Version: 1, Name: "first", Checksum: strings.Repeat("0", 64)}}, wantErr: ErrChecksumMismatch},
		{name: "duplicate applied", migrations: []Migration{base}, applied: []AppliedMigration{{Version: 1, Name: "first", Checksum: base.Checksum}, {Version: 1, Name: "first", Checksum: base.Checksum}}, wantErr: ErrDuplicateAppliedVersion},
		{name: "duplicate catalog", migrations: []Migration{base, base}, wantErr: ErrDuplicateVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateHistory(tt.migrations, tt.applied)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("ValidateHistory() unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ValidateHistory() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestCalculateStatus(t *testing.T) {
	appliedAt := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	first := Migration{Version: 1, Name: "first", Filename: "000001_first.up.sql", SQL: "SELECT 1;", Checksum: Checksum("SELECT 1;")}
	second := Migration{Version: 2, Name: "second", Filename: "000002_second.up.sql", SQL: "SELECT 2;", Checksum: Checksum("SELECT 2;")}
	duration := 1500 * time.Millisecond

	statuses, err := CalculateStatus([]Migration{second, first}, []AppliedMigration{{Version: 1, Name: "first", Checksum: first.Checksum, AppliedAt: appliedAt, ExecutionDuration: duration}})
	if err != nil {
		t.Fatalf("CalculateStatus() error: %v", err)
	}
	if len(statuses) != 2 || statuses[0].Version != 1 || statuses[1].Version != 2 {
		t.Fatalf("CalculateStatus() did not return sorted complete catalog: %#v", statuses)
	}
	if !statuses[0].Applied || statuses[0].AppliedAt == nil || !statuses[0].AppliedAt.Equal(appliedAt) || statuses[0].ExecutionDuration != duration {
		t.Errorf("applied status not copied from history: %#v", statuses[0])
	}
	if statuses[1].Applied || statuses[1].AppliedAt != nil || statuses[1].ExecutionDuration != 0 {
		t.Errorf("pending status has non-pending fields: %#v", statuses[1])
	}
}

func TestCalculateStatusValidatesHistoryFirst(t *testing.T) {
	migration := Migration{Version: 1, Name: "first", Checksum: "current"}
	_, err := CalculateStatus([]Migration{migration}, []AppliedMigration{{Version: 1, Name: "first", Checksum: "old"}})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("CalculateStatus() error = %v, want ErrChecksumMismatch", err)
	}
}

func TestCalculateStatusEmptyCatalog(t *testing.T) {
	got, err := CalculateStatus(nil, nil)
	if err != nil {
		t.Fatalf("CalculateStatus() error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("CalculateStatus() = %v, want empty result", got)
	}
}

func writeMigration(t *testing.T, dir, filename, sql string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(sql), 0o600); err != nil {
		t.Fatal(err)
	}
}


func TestLoadDirRejectsSessionAndSubscriptionOperations(t *testing.T) {
	unsupported := []string{
		"PREPARE TRANSACTION 'txid';",
		"CREATE SUBSCRIPTION sample CONNECTION 'host=localhost' PUBLICATION sample;",
		"DROP SUBSCRIPTION sample;",
		"DROP OWNED BY tele_arch_migrator;",
		"REASSIGN OWNED BY tele_arch_migrator TO another_role;",
		"CHECKPOINT;",
		"DISCARD ALL;",
		"SET ROLE postgres;",
		"SET SESSION ROLE postgres;",
		"SET SESSION AUTHORIZATION postgres;",
		"SET LOCAL SESSION AUTHORIZATION postgres;",
		"RESET SESSION AUTHORIZATION;",
		"ALTER SUBSCRIPTION sample REFRESH PUBLICATION;",
	}
	for i, sql := range unsupported {
		t.Run(fmt.Sprintf("statement_%02d", i+1), func(t *testing.T) {
			dir := t.TempDir()
			writeMigration(t, dir, "000001_rejected.up.sql", sql)
			_, err := LoadDir(dir)
			if !errors.Is(err, ErrNonTransactionalMigration) {
				t.Fatalf("LoadDir error = %v, want ErrNonTransactionalMigration", err)
			}
		})
	}
}
