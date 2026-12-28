package postgres

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Quantum103/Tele_arch/db/migrate/catalog"
	"github.com/jackc/pgx/v5"
)

const (
	historySchema = "public"
	historyTable  = "tele_arch_schema_migrations"
)

// NewRunner validates the active PostgreSQL session before taking ownership of
// the dedicated connection. When construction fails, conn remains owned by
// the caller and is deliberately not closed here.
func NewRunner(ctx context.Context, conn *pgx.Conn, cfg Config) (*Runner, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	if conn == nil {
		return nil, fmt.Errorf("%w: nil PostgreSQL connection", ErrInvalidConfig)
	}
	if conn.IsClosed() {
		return nil, fmt.Errorf("%w: PostgreSQL connection is already closed", ErrInvalidConfig)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("validate migration connection: %w", err)
	}

	normalized, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	if err := validateDatabaseIdentity(ctx, conn, normalized); err != nil {
		return nil, err
	}

	return &Runner{conn: conn, cfg: normalized}, nil
}

func normalizeConfig(cfg Config) (Config, error) {
	defaults := DefaultConfig()
	if cfg.ExpectedDatabase == "" {
		cfg.ExpectedDatabase = defaults.ExpectedDatabase
	} else if cfg.ExpectedDatabase != defaults.ExpectedDatabase {
		return Config{}, fmt.Errorf("%w: expected database is fixed by security policy", ErrInvalidConfig)
	}
	if cfg.ExpectedRole == "" {
		cfg.ExpectedRole = defaults.ExpectedRole
	} else if cfg.ExpectedRole != defaults.ExpectedRole {
		return Config{}, fmt.Errorf("%w: expected role is fixed by security policy", ErrInvalidConfig)
	}
	if cfg.AdvisoryLockKey == 0 {
		cfg.AdvisoryLockKey = defaults.AdvisoryLockKey
	}
	if cfg.LockPollInterval == 0 {
		cfg.LockPollInterval = defaults.LockPollInterval
	}
	if cfg.LockPollInterval < 0 {
		return Config{}, fmt.Errorf("%w: lock polling interval must be positive", ErrInvalidConfig)
	}
	return cfg, nil
}

func validateDatabaseIdentity(ctx context.Context, conn *pgx.Conn, cfg Config) error {
	var currentUser, sessionUser, currentDatabase string
	var bypassRLS, superuser bool
	err := conn.QueryRow(ctx, `
		SELECT current_user,
		       session_user,
		       current_database(),
		       r.rolbypassrls,
		       r.rolsuper
		FROM pg_catalog.pg_roles AS r
		WHERE r.rolname = current_user
	`).Scan(&currentUser, &sessionUser, &currentDatabase, &bypassRLS, &superuser)
	if err != nil {
		return fmt.Errorf("inspect active PostgreSQL migration identity: %w", err)
	}
	if currentDatabase != cfg.ExpectedDatabase {
		return fmt.Errorf("%w: connected database does not match the required database", ErrDatabaseIdentityMismatch)
	}
	if currentUser != cfg.ExpectedRole || sessionUser != cfg.ExpectedRole {
		return fmt.Errorf("%w: session must authenticate directly as the dedicated migration role", ErrRoleSecurityViolation)
	}
	if bypassRLS || superuser {
		return fmt.Errorf("%w: migration role must have NOSUPERUSER and NOBYPASSRLS", ErrRoleSecurityViolation)
	}
	return nil
}

func (r *Runner) checkOpen() error {
	if r == nil || r.conn == nil || r.closed || r.conn.IsClosed() {
		return ErrRunnerClosed
	}
	return nil
}

// validateMigrations checks the public catalog model without reimplementing
// filename parsing or checksum calculation. Transaction compatibility receives
// an additional runner-side defense because callers may construct Migration
// values directly instead of obtaining them from catalog.LoadDir.
func validateMigrations(migrations []catalog.Migration) ([]catalog.Migration, error) {
	ordered := append([]catalog.Migration(nil), migrations...)
	seen := make(map[int64]struct{}, len(ordered))
	for _, migration := range ordered {
		if migration.Version <= 0 {
			return nil, fmt.Errorf("%w: migration version must be positive", ErrHistoryConsistency)
		}
		if _, exists := seen[migration.Version]; exists {
			return nil, fmt.Errorf("%w: %w: version %d", ErrHistoryConsistency, catalog.ErrDuplicateVersion, migration.Version)
		}
		seen[migration.Version] = struct{}{}
		if strings.TrimSpace(migration.Name) == "" || strings.TrimSpace(migration.Filename) == "" {
			return nil, fmt.Errorf("%w: migration %d has an empty name or filename", ErrHistoryConsistency, migration.Version)
		}
		if strings.TrimSpace(migration.SQL) == "" {
			return nil, fmt.Errorf("migration %d: %w", migration.Version, catalog.ErrEmptyMigration)
		}

		filenameVersion, filenameName, err := catalog.ParseFilename(migration.Filename)
		if err != nil {
			return nil, fmt.Errorf("%w: migration %d filename: %w", ErrHistoryConsistency, migration.Version, err)
		}
		if filenameVersion != migration.Version || filenameName != migration.Name {
			return nil, fmt.Errorf("%w: migration %d filename metadata does not match its version and name", ErrHistoryConsistency, migration.Version)
		}
		if migration.Checksum != catalog.Checksum(migration.SQL) {
			return nil, fmt.Errorf("%w: migration %d checksum does not match its SQL content", ErrHistoryConsistency, migration.Version)
		}
		if err := validateTransactionalSQL(migration.SQL); err != nil {
			return nil, fmt.Errorf("migration %d (%s): %w", migration.Version, migration.Filename, err)
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Version < ordered[j].Version })
	return ordered, nil
}

// Close is idempotent. It deliberately uses an independent bounded context so
// an already-cancelled caller context cannot prevent the physical session from
// being closed and releasing any server-side session locks.
func (r *Runner) Close(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.conn == nil || r.conn.IsClosed() {
		r.closed = true
		return nil
	}
	cleanupCtx, cancel := cleanupContext()
	defer cancel()
	if err := r.conn.Close(cleanupCtx); err != nil {
		r.closed = true
		return fmt.Errorf("close migration database connection: %w", err)
	}
	r.closed = true
	return nil
}
