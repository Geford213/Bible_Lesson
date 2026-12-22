package postgres

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config contains only the technical settings required to create PostgreSQL
// connection pools. Application configuration is mapped to this type by the
// legacy database adapter.
type Config struct {
	Host           string
	Port           uint16
	Name           string
	User           string
	Password       string
	SystemPassword string
	SSLMode        string
	ConnectTimeout time.Duration
	MaxConns       int32
	MinConns       int32
}

const systemDatabaseUser = "bible_system"

// Pools separates student-scoped runtime traffic from trusted staff and
// background work. Runtime and System always use distinct PostgreSQL logins.
type Pools struct {
	Runtime *pgxpool.Pool
	System  *pgxpool.Pool
}

// Close releases both pools and is safe to call on a nil receiver.
func (p *Pools) Close() {
	if p == nil {
		return
	}
	if p.Runtime != nil {
		p.Runtime.Close()
	}
	if p.System != nil {
		p.System.Close()
	}
}

// Open creates one PostgreSQL pool and verifies database availability before
// returning it. No session-level RLS or system-access setting is installed.
func Open(ctx context.Context, cfg Config) (*pgxpool.Pool, error) {
	if ctx == nil {
		return nil, fmt.Errorf("open PostgreSQL pool: context is nil")
	}

	connectionURL := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.User, cfg.Password),
		Host:   net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))),
		Path:   "/" + cfg.Name,
	}
	query := url.Values{}
	query.Set("sslmode", cfg.SSLMode)
	connectionURL.RawQuery = query.Encode()

	poolConfig, err := pgxpool.ParseConfig(connectionURL.String())
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL configuration: %w", err)
	}
	poolConfig.MaxConns = cfg.MaxConns
	poolConfig.MinConns = cfg.MinConns
	poolConfig.ConnConfig.ConnectTimeout = cfg.ConnectTimeout

	// Student identity remains transaction-local and is applied only by the
	// repository scoped-pool adapter. A pool connection is never pre-scoped.
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL connection pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping PostgreSQL: %w", err)
	}
	return pool, nil
}

// OpenPools creates the separate bible_runtime and bible_system pools. Their
// combined maximum connection count remains bounded by Config.MaxConns.
func OpenPools(ctx context.Context, cfg Config) (*Pools, error) {
	return openPoolsWith(ctx, cfg, Open)
}

type poolOpener func(context.Context, Config) (*pgxpool.Pool, error)

func openPoolsWith(ctx context.Context, cfg Config, openPool poolOpener) (*Pools, error) {
	if cfg.MaxConns < 2 {
		return nil, fmt.Errorf("DATABASE_MAX_CONNS must be at least 2 when separate runtime and system pools are enabled")
	}
	if cfg.SystemPassword == "" || cfg.SystemPassword == cfg.Password {
		return nil, fmt.Errorf("DATABASE_SYSTEM_PASSWORD must be set and differ from DATABASE_PASSWORD")
	}
	if openPool == nil {
		return nil, fmt.Errorf("PostgreSQL pool opener is not configured")
	}

	runtimeConfig, systemConfig := splitPoolConfigs(cfg)

	runtimePool, err := openPool(ctx, runtimeConfig)
	if err != nil {
		return nil, fmt.Errorf("open bible_runtime PostgreSQL pool: %w", err)
	}

	systemPool, err := openPool(ctx, systemConfig)
	if err != nil {
		runtimePool.Close()
		return nil, fmt.Errorf("open bible_system PostgreSQL pool: %w", err)
	}
	return &Pools{Runtime: runtimePool, System: systemPool}, nil
}

func splitPoolConfigs(cfg Config) (runtimeConfig, systemConfig Config) {
	systemMax := cfg.MaxConns / 3
	if systemMax < 1 {
		systemMax = 1
	}
	runtimeMax := cfg.MaxConns - systemMax

	systemMin := cfg.MinConns / 3
	runtimeMin := cfg.MinConns - systemMin
	if runtimeMin > runtimeMax {
		systemMin += runtimeMin - runtimeMax
		runtimeMin = runtimeMax
	}

	runtimeConfig = cfg
	runtimeConfig.MaxConns = runtimeMax
	runtimeConfig.MinConns = runtimeMin

	systemConfig = cfg
	systemConfig.User = systemDatabaseUser
	systemConfig.Password = cfg.SystemPassword
	systemConfig.MaxConns = systemMax
	systemConfig.MinConns = systemMin

	return runtimeConfig, systemConfig
}
