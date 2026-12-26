package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testPoolConfig() Config {
	return Config{
		Host: "127.0.0.1", Port: 5432, Name: "bible_test",
		User: "bible_runtime", Password: "runtime-secret",
		SystemPassword: "system-secret", StaffPassword: "staff-secret",
		WorkerPassword: "worker-secret", SSLMode: "disable",
		ConnectTimeout: time.Second, MaxConns: 10, MinConns: 1,
	}
}

func newIdlePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	poolConfig, err := pgxpool.ParseConfig("postgres://unused:unused@127.0.0.1:5432/unused?sslmode=disable")
	if err != nil {
		t.Fatalf("parse idle test pool config: %v", err)
	}
	poolConfig.MaxConns = 1
	returnPool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		t.Fatalf("create idle test pool: %v", err)
	}
	return returnPool
}

func assertPoolClosed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	connection, err := pool.Acquire(ctx)
	if err == nil {
		connection.Release()
		t.Fatal("pool remained usable after Close()")
	}
}

func TestSplitPoolConfigsKeepCredentialsAndGlobalConnectionBudget(t *testing.T) {
	cfg := testPoolConfig()
	cfg.MinConns = 8

	configs := splitPoolConfigs(cfg)
	if len(configs) != 4 {
		t.Fatalf("pool config count = %d, want 4", len(configs))
	}

	wantUsers := []string{"bible_runtime", systemDatabaseUser, staffDatabaseUser, workerDatabaseUser}
	wantPasswords := []string{"runtime-secret", "system-secret", "staff-secret", "worker-secret"}
	var maximumTotal, minimumTotal int32
	for index, poolConfig := range configs {
		if poolConfig.User != wantUsers[index] || poolConfig.Password != wantPasswords[index] {
			t.Errorf("pool %d credentials = %q, want %q", index, poolConfig.User, wantUsers[index])
		}
		if poolConfig.MaxConns < 1 {
			t.Errorf("pool %q has non-positive maximum %d", poolConfig.User, poolConfig.MaxConns)
		}
		if poolConfig.MinConns < 0 || poolConfig.MinConns > poolConfig.MaxConns {
			t.Errorf("pool %q has invalid minimum/maximum %d/%d",
				poolConfig.User, poolConfig.MinConns, poolConfig.MaxConns)
		}
		maximumTotal += poolConfig.MaxConns
		minimumTotal += poolConfig.MinConns
	}
	if maximumTotal != cfg.MaxConns {
		t.Fatalf("combined pool maximum = %d, want %d", maximumTotal, cfg.MaxConns)
	}
	if minimumTotal != cfg.MinConns {
		t.Fatalf("combined pool minimum = %d, want %d", minimumTotal, cfg.MinConns)
	}
	if configs[0].MaxConns != 5 || configs[1].MaxConns != 3 ||
		configs[2].MaxConns != 1 || configs[3].MaxConns != 1 {
		t.Fatalf("unexpected 10-connection split: runtime=%d system=%d staff=%d worker=%d",
			configs[0].MaxConns, configs[1].MaxConns, configs[2].MaxConns, configs[3].MaxConns)
	}
}

func TestSplitPoolConfigsSupportsMinimumFourConnections(t *testing.T) {
	cfg := testPoolConfig()
	cfg.MaxConns = 4
	cfg.MinConns = 4

	configs := splitPoolConfigs(cfg)
	wantMaximums := []int32{1, 1, 1, 1}
	for index, poolConfig := range configs {
		if poolConfig.MaxConns != wantMaximums[index] || poolConfig.MinConns != 1 {
			t.Errorf("pool %q limits = %d/%d, want 1/1",
				poolConfig.User, poolConfig.MaxConns, poolConfig.MinConns)
		}
	}
}

func TestSplitPoolConfigsKeepsLowMinimumOnRuntimePool(t *testing.T) {
	cfg := testPoolConfig()
	configs := splitPoolConfigs(cfg)
	if configs[0].MinConns != 1 || configs[1].MinConns != 0 ||
		configs[2].MinConns != 0 || configs[3].MinConns != 0 {
		t.Fatalf("default minimum allocation = runtime:%d system:%d staff:%d worker:%d, want 1/0/0/0",
			configs[0].MinConns, configs[1].MinConns, configs[2].MinConns, configs[3].MinConns)
	}
}

func TestOpenPoolsRejectsUnsafeConfigurationBeforeOpening(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "insufficient connection budget", mutate: func(cfg *Config) { cfg.MaxConns = 3 }},
		{name: "negative minimum connection budget", mutate: func(cfg *Config) { cfg.MinConns = -1 }},
		{name: "minimum exceeds global maximum", mutate: func(cfg *Config) { cfg.MinConns = cfg.MaxConns + 1 }},
		{name: "runtime login must remain least privilege", mutate: func(cfg *Config) { cfg.User = "bible_app" }},
		{name: "missing system password", mutate: func(cfg *Config) { cfg.SystemPassword = "" }},
		{name: "missing staff password", mutate: func(cfg *Config) { cfg.StaffPassword = "" }},
		{name: "missing worker password", mutate: func(cfg *Config) { cfg.WorkerPassword = "" }},
		{name: "duplicate runtime and system passwords", mutate: func(cfg *Config) { cfg.SystemPassword = cfg.Password }},
		{name: "duplicate staff and worker passwords", mutate: func(cfg *Config) { cfg.WorkerPassword = cfg.StaffPassword }},
		{name: "nil context", mutate: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := testPoolConfig()
			ctx := context.Background()
			if test.mutate != nil {
				test.mutate(&cfg)
			} else {
				ctx = nil
			}
			calls := 0
			pools, err := openPoolsWith(ctx, cfg, func(context.Context, Config) (*pgxpool.Pool, error) {
				calls++
				return nil, errors.New("opener must not be called for invalid configuration")
			})
			if err == nil || pools != nil {
				t.Fatalf("openPoolsWith() = (%v, %v), want an error and nil pools", pools, err)
			}
			if calls != 0 {
				t.Fatalf("pool opener calls = %d, want 0", calls)
			}
		})
	}
}

func TestOpenPoolsCreatesFourDistinctPoolsAndUsesBoundedConfigs(t *testing.T) {
	cfg := testPoolConfig()
	opened := make([]*pgxpool.Pool, 0, 4)
	seenUsers := make([]string, 0, 4)
	pools, err := openPoolsWith(context.Background(), cfg, func(_ context.Context, poolConfig Config) (*pgxpool.Pool, error) {
		seenUsers = append(seenUsers, poolConfig.User)
		openedPool := newIdlePool(t)
		opened = append(opened, openedPool)
		return openedPool, nil
	})
	if err != nil {
		t.Fatalf("openPoolsWith() error = %v", err)
	}
	if len(opened) != 4 || len(seenUsers) != 4 {
		t.Fatalf("opened pool count/users = %d/%v, want four", len(opened), seenUsers)
	}
	if pools.Runtime != opened[0] || pools.System != opened[1] ||
		pools.Staff != opened[2] || pools.Worker != opened[3] {
		t.Fatal("returned pool fields do not match the corresponding login pools")
	}
	wantUsers := []string{"bible_runtime", systemDatabaseUser, staffDatabaseUser, workerDatabaseUser}
	for index, want := range wantUsers {
		if seenUsers[index] != want {
			t.Errorf("opened user %d = %q, want %q", index, seenUsers[index], want)
		}
	}
	pools.Close()
	for _, pool := range opened {
		assertPoolClosed(t, pool)
	}
}

func TestOpenPoolsClosesPreviouslyOpenedPoolsWhenLaterPoolFails(t *testing.T) {
	tests := []struct {
		name      string
		failAt    int
		wantUsers []string
	}{
		{name: "system pool fails", failAt: 2, wantUsers: []string{"bible_runtime", systemDatabaseUser}},
		{name: "staff pool fails", failAt: 3, wantUsers: []string{"bible_runtime", systemDatabaseUser, staffDatabaseUser}},
		{name: "worker pool fails", failAt: 4, wantUsers: []string{"bible_runtime", systemDatabaseUser, staffDatabaseUser, workerDatabaseUser}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := testPoolConfig()
			opened := make([]*pgxpool.Pool, 0, test.failAt-1)
			seenUsers := make([]string, 0, test.failAt)
			pools, openErr := openPoolsWith(context.Background(), cfg, func(_ context.Context, poolConfig Config) (*pgxpool.Pool, error) {
				seenUsers = append(seenUsers, poolConfig.User)
				if len(seenUsers) == test.failAt {
					return nil, errors.New("simulated pool failure")
				}
				pool := newIdlePool(t)
				opened = append(opened, pool)
				return pool, nil
			})
			if openErr == nil || pools != nil {
				t.Fatalf("openPoolsWith() = (%v, %v), want an error and nil pools", pools, openErr)
			}
			if len(opened) != test.failAt-1 || len(seenUsers) != test.failAt {
				t.Fatalf("opened pools/users = %d/%v, want %d opened and %d attempts",
					len(opened), seenUsers, test.failAt-1, test.failAt)
			}
			for index, want := range test.wantUsers {
				if seenUsers[index] != want {
					t.Errorf("opened user %d = %q, want %q", index, seenUsers[index], want)
				}
			}
			for _, pool := range opened {
				assertPoolClosed(t, pool)
			}
		})
	}
}

func TestOpenReturnsErrorWhenPostgresIsUnavailable(t *testing.T) {
	cfg := Config{
		Host: "127.0.0.1", Port: 1, Name: "bible_test",
		User: "bible_runtime", Password: "invalid", SSLMode: "disable",
		ConnectTimeout: 100 * time.Millisecond, MaxConns: 1,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	pool, err := Open(ctx, cfg)
	if err == nil {
		if pool != nil {
			pool.Close()
		}
		t.Fatal("Open() must fail when PostgreSQL is unavailable")
	}
	if pool != nil {
		pool.Close()
		t.Fatal("Open() returned a non-nil pool with an error")
	}
}

func TestPoolsCloseIsNilSafe(t *testing.T) {
	var nilPools *Pools
	nilPools.Close()
	(&Pools{}).Close()
}
