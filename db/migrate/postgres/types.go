package postgres

import (
	"context"
	"sync"
	"time"

	"github.com/Quantum103/Tele_arch/db/migrate/catalog"
	"github.com/jackc/pgx/v5"
)

// DefaultAdvisoryLockKey is a project-specific PostgreSQL bigint advisory-lock key.
const DefaultAdvisoryLockKey int64 = 0x54454c4541524348

// Config defines the expected database identity and lock behavior.
type Config struct {
	ExpectedDatabase string
	ExpectedRole     string
	AdvisoryLockKey  int64
	LockPollInterval time.Duration
}

// DefaultConfig returns the production identity and lock defaults for Tele_arch.
func DefaultConfig() Config {
	return Config{
		ExpectedDatabase: "tele_arch",
		ExpectedRole:     "tele_arch_migrator",
		AdvisoryLockKey:  DefaultAdvisoryLockKey,
		LockPollInterval: 250 * time.Millisecond,
	}
}

// Runner owns a dedicated pgx connection. Construct it with NewRunner; do not
// use the zero value or share the connection with runtime services.
type Runner struct {
	conn   *pgx.Conn
	cfg    Config
	mu     sync.Mutex
	closed bool
}

// MigrationRunner is the public behavior exposed by the PostgreSQL runner.
type MigrationRunner interface {
	// Up applies all pending migrations in ascending version order.
	Up(ctx context.Context, migrations []catalog.Migration) error
	// Status returns one status item for every discovered migration.
	Status(ctx context.Context, migrations []catalog.Migration) ([]catalog.MigrationStatus, error)
	// Version returns the highest applied version. found is false when history
	// does not exist or contains no applied migrations.
	Version(ctx context.Context) (version int64, found bool, err error)
	// Close releases any held advisory lock and closes the owned connection.
	Close(ctx context.Context) error
}
