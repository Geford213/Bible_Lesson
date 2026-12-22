package database

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Pools remains an alias so existing Composition Root and repository
// construction code keep their current type and method compatibility.
type Pools = platformpostgres.Pools

// Open is retained as a compatibility facade for callers using config's
// DatabaseConfig. New infrastructure code should use platform/postgres.
func Open(ctx context.Context, cfg config.DatabaseConfig) (*pgxpool.Pool, error) {
	return platformpostgres.Open(ctx, toPlatformConfig(cfg))
}

// OpenPools is retained as a compatibility facade. Runtime/System pool
// separation and connection-budget allocation live in platform/postgres.
func OpenPools(ctx context.Context, cfg config.DatabaseConfig) (*Pools, error) {
	return platformpostgres.OpenPools(ctx, toPlatformConfig(cfg))
}

func toPlatformConfig(cfg config.DatabaseConfig) platformpostgres.Config {
	return platformpostgres.Config{
		Host: cfg.Host, Port: cfg.Port, Name: cfg.Name,
		User: cfg.User, Password: cfg.Password, SystemPassword: cfg.SystemPassword,
		SSLMode: cfg.SSLMode, ConnectTimeout: cfg.ConnectTimeout,
		MaxConns: cfg.MaxConns, MinConns: cfg.MinConns,
	}
}
