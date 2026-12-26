package postgres

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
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
	StaffPassword  string
	WorkerPassword string
	SSLMode        string
	ConnectTimeout time.Duration
	MaxConns       int32
	MinConns       int32
}

const (
	systemDatabaseUser = "bible_system"
	staffDatabaseUser  = "bible_staff"
	workerDatabaseUser = "bible_worker"
)

// Pools keeps the legacy System pool while exposing isolated Runtime, Staff,
// and Worker connections for incremental adoption by application modules.
type Pools struct {
	Runtime *pgxpool.Pool
	System  *pgxpool.Pool
	Staff   *pgxpool.Pool
	Worker  *pgxpool.Pool
}

// Close releases every configured pool and is safe to call on a nil receiver.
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
	if p.Staff != nil {
		p.Staff.Close()
	}
	if p.Worker != nil {
		p.Worker.Close()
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

	// Identity remains transaction-local. A pool connection is never
	// pre-scoped and must not retain an actor context between transactions.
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

// OpenPools creates four distinct PostgreSQL login pools. The historical
// bible_system pool remains available for compatibility until old workflows
// are migrated; new callers should use Staff or Worker instead. The sum of
// the four MaxConns values never exceeds Config.MaxConns.
func OpenPools(ctx context.Context, cfg Config) (*Pools, error) {
	return openPoolsWith(ctx, cfg, Open)
}

type poolOpener func(context.Context, Config) (*pgxpool.Pool, error)

func openPoolsWith(ctx context.Context, cfg Config, openPool poolOpener) (*Pools, error) {
	if ctx == nil {
		return nil, fmt.Errorf("open PostgreSQL pools: context is nil")
	}
	if cfg.MaxConns < 4 {
		return nil, fmt.Errorf("DATABASE_MAX_CONNS must be at least 4 when four isolated database pools are enabled")
	}
	if cfg.MinConns < 0 || cfg.MinConns > cfg.MaxConns {
		return nil, fmt.Errorf("DATABASE_MIN_CONNS must be between 0 and DATABASE_MAX_CONNS")
	}
	if cfg.User != "bible_runtime" {
		return nil, fmt.Errorf("DATABASE_USER must be bible_runtime")
	}
	if err := validateDistinctPasswords(cfg); err != nil {
		return nil, err
	}
	if openPool == nil {
		return nil, fmt.Errorf("PostgreSQL pool opener is not configured")
	}

	configs := splitPoolConfigs(cfg)
	pools := make([]*pgxpool.Pool, 0, len(configs))
	roles := []string{"bible_runtime", systemDatabaseUser, staffDatabaseUser, workerDatabaseUser}
	for index, poolConfig := range configs {
		pool, err := openPool(ctx, poolConfig)
		if err != nil {
			if pool != nil {
				pool.Close()
			}
			for _, opened := range pools {
				opened.Close()
			}
			return nil, fmt.Errorf("open %s PostgreSQL pool: %w", roles[index], err)
		}
		if pool == nil {
			for _, opened := range pools {
				opened.Close()
			}
			return nil, fmt.Errorf("open %s PostgreSQL pool: opener returned a nil pool", roles[index])
		}
		pools = append(pools, pool)
	}

	return &Pools{
		Runtime: pools[0],
		System:  pools[1],
		Staff:   pools[2],
		Worker:  pools[3],
	}, nil
}

func validateDistinctPasswords(cfg Config) error {
	passwords := []struct {
		name  string
		value string
	}{
		{name: "DATABASE_PASSWORD", value: cfg.Password},
		{name: "DATABASE_SYSTEM_PASSWORD", value: cfg.SystemPassword},
		{name: "STAFF_DATABASE_PASSWORD", value: cfg.StaffPassword},
		{name: "WORKER_DATABASE_PASSWORD", value: cfg.WorkerPassword},
	}
	seen := make(map[string]string, len(passwords))
	for _, password := range passwords {
		if strings.TrimSpace(password.value) == "" {
			return fmt.Errorf("%s is required", password.name)
		}
		if previous, ok := seen[password.value]; ok {
			return fmt.Errorf("%s must differ from %s", password.name, previous)
		}
		seen[password.value] = password.name
	}
	return nil
}

// splitPoolConfigs preserves the legacy System pool's previous one-third
// budget and reserves one slot each for the new Staff and Worker pools. The
// remaining capacity goes to Runtime. Minimum connections are assigned within
// each pool's maximum, preferring Runtime and then System during compatibility.
func splitPoolConfigs(cfg Config) []Config {
	staffMax := int32(1)
	workerMax := int32(1)

	// Keep the legacy System pool's previous one-third budget during the
	// compatibility period; the new Staff/Worker pools each reserve one slot.
	systemMax := cfg.MaxConns / 3
	if systemMax < 1 {
		systemMax = 1
	}
	runtimeMax := cfg.MaxConns - systemMax - staffMax - workerMax

	maxima := []int32{runtimeMax, systemMax, staffMax, workerMax}
	minima := distributeMinimumConnections(maxima, cfg.MinConns)

	runtimeConfig := cfg
	runtimeConfig.MaxConns, runtimeConfig.MinConns = maxima[0], minima[0]

	systemConfig := cfg
	systemConfig.User = systemDatabaseUser
	systemConfig.Password = cfg.SystemPassword
	systemConfig.MaxConns, systemConfig.MinConns = maxima[1], minima[1]

	staffConfig := cfg
	staffConfig.User = staffDatabaseUser
	staffConfig.Password = cfg.StaffPassword
	staffConfig.MaxConns, staffConfig.MinConns = maxima[2], minima[2]

	workerConfig := cfg
	workerConfig.User = workerDatabaseUser
	workerConfig.Password = cfg.WorkerPassword
	workerConfig.MaxConns, workerConfig.MinConns = maxima[3], minima[3]

	return []Config{runtimeConfig, systemConfig, staffConfig, workerConfig}
}

func distributeMinimumConnections(maxima []int32, requested int32) []int32 {
	minima := make([]int32, len(maxima))
	remaining := requested
	for index, maximum := range maxima {
		if remaining <= 0 {
			break
		}
		allocation := maximum
		if allocation > remaining {
			allocation = remaining
		}
		minima[index] = allocation
		remaining -= allocation
	}
	return minima
}
