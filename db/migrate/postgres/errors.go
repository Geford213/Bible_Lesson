package postgres

import "errors"

var (
	// ErrDatabaseIdentityMismatch means the active session is connected to a
	// database other than the one the migration engine is allowed to modify.
	ErrDatabaseIdentityMismatch = errors.New("postgres migration database identity mismatch")
	// ErrRoleSecurityViolation means the active session is not the dedicated,
	// non-privileged migration role.
	ErrRoleSecurityViolation = errors.New("postgres migration role security violation")
	// ErrHistoryOwnershipMismatch means the history table is not owned by the
	// dedicated migration role.
	ErrHistoryOwnershipMismatch = errors.New("migration history table ownership mismatch")
	// ErrIncompatibleHistorySchema means the existing history table does not
	// implement the immutable migration-history contract.
	ErrIncompatibleHistorySchema = errors.New("incompatible migration history schema")
	// ErrAdvisoryLockAcquisition means the runner could not acquire its
	// session-level advisory lock.
	ErrAdvisoryLockAcquisition = errors.New("could not acquire migration advisory lock")
	// ErrMigrationExecution wraps an SQL or history-write failure for one
	// migration. The original PostgreSQL error remains available via Unwrap.
	ErrMigrationExecution = errors.New("migration execution failed")
	// ErrHistoryConsistency means applied history does not match the catalog.
	ErrHistoryConsistency = errors.New("migration history is inconsistent")
	// ErrRunnerClosed means an operation was attempted after Close.
	ErrRunnerClosed = errors.New("postgres migration runner is closed")
	// ErrInvalidConfig means the runner configuration attempts to override a
	// fixed security policy or contains an invalid operational setting.
	ErrInvalidConfig = errors.New("invalid postgres migration runner configuration")
	// ErrUnsupportedMigrationSQL means a migration contains an operation that
	// cannot safely run inside the runner's per-migration transaction.
	ErrUnsupportedMigrationSQL = errors.New("unsupported transactional migration SQL")
)
