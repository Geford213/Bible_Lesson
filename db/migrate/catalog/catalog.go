package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const migrationSuffix = ".up.sql"

// ParseFilename parses a supported up-only migration filename.
// The version must be exactly six ASCII digits and the name must be
// lowercase snake_case using ASCII letters and digits.
func ParseFilename(filename string) (version int64, name string, err error) {
	invalid := func() (int64, string, error) {
		return 0, "", fmt.Errorf("%w: %q", ErrInvalidFilename, filename)
	}

	if len(filename) < 6+1+1+len(migrationSuffix) || !strings.HasSuffix(filename, migrationSuffix) {
		return invalid()
	}
	for i := 0; i < 6; i++ {
		if filename[i] < '0' || filename[i] > '9' {
			return invalid()
		}
	}
	if filename[6] != '_' {
		return invalid()
	}

	parsedVersion, parseErr := strconv.ParseInt(filename[:6], 10, 64)
	if parseErr != nil {
		return 0, "", fmt.Errorf("%w: %q: invalid numeric version: %v", ErrInvalidFilename, filename, parseErr)
	}
	if parsedVersion <= 0 {
		return invalid()
	}

	parsedName := filename[7 : len(filename)-len(migrationSuffix)]
	if !validMigrationName(parsedName) {
		return invalid()
	}
	return parsedVersion, parsedName, nil
}

func validMigrationName(name string) bool {
	if len(name) == 0 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	previousUnderscore := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			previousUnderscore = false
		case c == '_':
			if previousUnderscore || i == len(name)-1 {
				return false
			}
			previousUnderscore = true
		default:
			return false
		}
	}
	return true
}

// LoadDir discovers and validates direct regular SQL files in dir.
// No partially populated catalog is returned when any file is invalid.
func LoadDir(dir string) ([]Migration, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read migration directory %q: %w", dir, err)
	}

	migrations := make([]Migration, 0, len(entries))
	versions := make(map[int64]string, len(entries))
	for _, entry := range entries {
		// Only direct regular files are considered. In particular, do not
		// follow symlinks or recurse into subdirectories.
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".sql") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return nil, fmt.Errorf("inspect migration file %q: %w", entry.Name(), statErr)
		}
		if !info.Mode().IsRegular() {
			continue
		}

		version, name, parseErr := ParseFilename(entry.Name())
		if parseErr != nil {
			return nil, parseErr
		}
		if previous, exists := versions[version]; exists {
			return nil, fmt.Errorf("%w: version %06d is used by %q and %q", ErrDuplicateVersion, version, previous, entry.Name())
		}

		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, fmt.Errorf("read migration file %q: %w", entry.Name(), readErr)
		}
		if !utf8.Valid(raw) {
			return nil, fmt.Errorf("%w: %q contains invalid UTF-8", ErrMalformedMigration, entry.Name())
		}
		for _, b := range raw {
			if b == 0 {
				return nil, fmt.Errorf("%w: %q contains a NUL byte", ErrMalformedMigration, entry.Name())
			}
		}

		sql := string(raw)
		tokens, lexErr := lexSQL(sql)
		if lexErr != nil {
			return nil, fmt.Errorf("%w: %q: %v", ErrMalformedMigration, entry.Name(), lexErr)
		}
		if !hasSQLContent(tokens) {
			return nil, fmt.Errorf("%w: %q", ErrEmptyMigration, entry.Name())
		}
		if statement := findNonTransactionalStatement(tokens); statement != "" {
			return nil, fmt.Errorf("%w: %q contains %s", ErrNonTransactionalMigration, entry.Name(), statement)
		}

		versions[version] = entry.Name()
		migrations = append(migrations, Migration{
			Version:  version,
			Name:     name,
			Filename: entry.Name(),
			SQL:      sql,
			Checksum: Checksum(sql),
		})
	}

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].Version < migrations[j].Version
	})
	return migrations, nil
}

// Checksum returns the lowercase hexadecimal SHA-256 digest of the exact SQL bytes.
func Checksum(sql string) string {
	sum := sha256.Sum256([]byte(sql))
	return hex.EncodeToString(sum[:])
}

// ValidateHistory verifies that applied history is an immutable subset of the
// current catalog. It rejects duplicate versions before comparing records.
func ValidateHistory(migrations []Migration, applied []AppliedMigration) error {
	catalogByVersion := make(map[int64]Migration, len(migrations))
	for _, migration := range migrations {
		if _, exists := catalogByVersion[migration.Version]; exists {
			return fmt.Errorf("%w: version %d", ErrDuplicateVersion, migration.Version)
		}
		catalogByVersion[migration.Version] = migration
	}

	appliedByVersion := make(map[int64]AppliedMigration, len(applied))
	for _, record := range applied {
		if _, exists := appliedByVersion[record.Version]; exists {
			return fmt.Errorf("%w: version %d", ErrDuplicateAppliedVersion, record.Version)
		}
		appliedByVersion[record.Version] = record
	}

	for _, record := range applied {
		migration, exists := catalogByVersion[record.Version]
		if !exists {
			return fmt.Errorf("%w: applied version %d (%s)", ErrMissingMigration, record.Version, record.Name)
		}
		if migration.Name != record.Name {
			return fmt.Errorf("%w: version %d: catalog has %q, history has %q", ErrHistoryNameMismatch, record.Version, migration.Name, record.Name)
		}
		if migration.Checksum != record.Checksum {
			return fmt.Errorf("%w: version %d (%s)", ErrChecksumMismatch, record.Version, record.Name)
		}
	}
	return nil
}

// CalculateStatus returns one status for every catalog entry in ascending
// version order, after validating all already-applied history records.
func CalculateStatus(migrations []Migration, applied []AppliedMigration) ([]MigrationStatus, error) {
	if err := ValidateHistory(migrations, applied); err != nil {
		return nil, err
	}

	appliedByVersion := make(map[int64]AppliedMigration, len(applied))
	for _, record := range applied {
		appliedByVersion[record.Version] = record
	}

	ordered := append([]Migration(nil), migrations...)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].Version < ordered[j].Version
	})

	statuses := make([]MigrationStatus, 0, len(ordered))
	for _, migration := range ordered {
		status := MigrationStatus{Migration: migration}
		if record, exists := appliedByVersion[migration.Version]; exists {
			appliedAt := record.AppliedAt
			status.Applied = true
			status.AppliedAt = &appliedAt
			status.ExecutionDuration = record.ExecutionDuration
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}

func hasSQLContent(tokens []sqlToken) bool {
	for _, token := range tokens {
		if token.kind != tokenSemicolon {
			return true
		}
	}
	return false
}
