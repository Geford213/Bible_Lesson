package database

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Open создаёт пул PostgreSQL и проверяет доступность БД до запуска HTTP-сервера.
func Open(ctx context.Context, cfg config.DatabaseConfig) (*pgxpool.Pool, error) {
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

	// No connection receives a system-access GUC. Student identity is attached
	// only inside transaction-local repository scopes.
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

const systemDatabaseUser = "bible_system"

// Pools separates student-scoped traffic from trusted staff and background work.
// The combined maximum is still bounded by DATABASE_MAX_CONNS.
type Pools struct {
	Runtime *pgxpool.Pool
	System  *pgxpool.Pool
}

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

func OpenPools(ctx context.Context, cfg config.DatabaseConfig) (*Pools, error) {
	if cfg.MaxConns < 2 {
		return nil, fmt.Errorf("DATABASE_MAX_CONNS must be at least 2 when separate runtime and system pools are enabled")
	}
	if cfg.SystemPassword == "" || cfg.SystemPassword == cfg.Password {
		return nil, fmt.Errorf("DATABASE_SYSTEM_PASSWORD must be set and differ from DATABASE_PASSWORD")
	}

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

	runtimeConfig := cfg
	runtimeConfig.MaxConns = runtimeMax
	runtimeConfig.MinConns = runtimeMin

	systemConfig := cfg
	systemConfig.User = systemDatabaseUser
	systemConfig.Password = cfg.SystemPassword
	systemConfig.MaxConns = systemMax
	systemConfig.MinConns = systemMin

	runtimePool, err := Open(ctx, runtimeConfig)
	if err != nil {
		return nil, fmt.Errorf("open bible_runtime PostgreSQL pool: %w", err)
	}
	systemPool, err := Open(ctx, systemConfig)
	if err != nil {
		runtimePool.Close()
		return nil, fmt.Errorf("open bible_system PostgreSQL pool: %w", err)
	}
	return &Pools{Runtime: runtimePool, System: systemPool}, nil
}
