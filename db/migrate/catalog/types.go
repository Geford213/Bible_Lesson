package catalog

import "time"

// Migration is one immutable, up-only SQL migration loaded from disk.
type Migration struct {
	// Version is the positive numeric prefix parsed from Filename.
	Version int64
	// Name is the snake_case identifier between the version and the suffix.
	Name string
	// Filename is the original migration filename.
	Filename string
	// SQL is the exact UTF-8 file content; it is never normalized before hashing.
	SQL string
	// Checksum is the lowercase hexadecimal SHA-256 digest of the exact SQL bytes.
	Checksum string
}

// AppliedMigration is an immutable record read from migration history.
type AppliedMigration struct {
	Version           int64
	Name              string
	Checksum          string
	AppliedAt         time.Time
	ExecutionDuration time.Duration
}

// MigrationStatus combines a discovered migration with its database state.
// AppliedAt is nil and ExecutionDuration is zero while the migration is pending.
type MigrationStatus struct {
	Migration
	Applied           bool
	AppliedAt         *time.Time
	ExecutionDuration time.Duration
}
