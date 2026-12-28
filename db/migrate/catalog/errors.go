package catalog

import "errors"

var (
	// ErrInvalidFilename indicates that a SQL file does not use the supported
	// NNNNNN_name.up.sql filename format.
	ErrInvalidFilename = errors.New("invalid migration filename")
	// ErrDuplicateVersion indicates that more than one file has the same version.
	ErrDuplicateVersion = errors.New("duplicate migration version")
	// ErrEmptyMigration indicates that a migration contains no SQL statement.
	ErrEmptyMigration = errors.New("empty migration")
	// ErrMalformedMigration indicates invalid encoding or malformed migration content.
	ErrMalformedMigration = errors.New("malformed migration")
	// ErrNonTransactionalMigration indicates SQL that cannot be safely executed
	// inside the engine's per-migration transaction.
	ErrNonTransactionalMigration = errors.New("non-transactional migration statement")
	// ErrMissingMigration indicates an applied history version has no matching file.
	ErrMissingMigration = errors.New("applied migration file is missing")
	// ErrChecksumMismatch indicates an applied migration's file content changed.
	ErrChecksumMismatch = errors.New("migration checksum mismatch")
	// ErrHistoryNameMismatch indicates that an applied migration's name changed.
	ErrHistoryNameMismatch = errors.New("migration name mismatch")
	// ErrDuplicateAppliedVersion indicates corrupt history with repeated versions.
	ErrDuplicateAppliedVersion = errors.New("duplicate applied migration version")
)
