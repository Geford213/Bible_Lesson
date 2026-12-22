package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSplitPoolConfigsKeepRuntimeAndSystemCredentialsAndBudgets(t *testing.T) {
	cfg := Config{
		Host: "127.0.0.1", Port: 5432, Name: "bible_test",
		User: "bible_runtime", Password: "runtime-secret",
		SystemPassword: "system-secret", SSLMode: "disable",
		MaxConns: 10, MinConns: 8,
	}

	runtimeConfig, systemConfig := splitPoolConfigs(cfg)

	if runtimeConfig.User != "bible_runtime" || runtimeConfig.Password != "runtime-secret" {
		t.Fatalf("runtime credentials changed: user=%q", runtimeConfig.User)
	}
	if systemConfig.User != systemDatabaseUser || systemConfig.Password != "system-secret" {
		t.Fatalf("system credentials are not isolated: user=%q", systemConfig.User)
	}
	if runtimeConfig.MaxConns != 7 || systemConfig.MaxConns != 3 {
		t.Fatalf("pool maximums = runtime:%d system:%d, want runtime:7 system:3",
			runtimeConfig.MaxConns, systemConfig.MaxConns)
	}
	if runtimeConfig.MaxConns+systemConfig.MaxConns != cfg.MaxConns {
		t.Fatalf("combined pool maximum = %d, want %d",
			runtimeConfig.MaxConns+systemConfig.MaxConns, cfg.MaxConns)
	}
	if runtimeConfig.MinConns+systemConfig.MinConns != cfg.MinConns {
		t.Fatalf("combined pool minimum = %d, want %d",
			runtimeConfig.MinConns+systemConfig.MinConns, cfg.MinConns)
	}
	if runtimeConfig.MinConns > runtimeConfig.MaxConns ||
		systemConfig.MinConns > systemConfig.MaxConns {
		t.Fatal("a pool minimum exceeds its maximum")
	}
}

func TestSplitPoolConfigsPreservesMinimumWhenBothPoolsHaveOneSlot(t *testing.T) {
	cfg := Config{
		User: "bible_runtime", Password: "runtime-secret",
		SystemPassword: "system-secret", MaxConns: 2, MinConns: 2,
	}

	runtimeConfig, systemConfig := splitPoolConfigs(cfg)
	if runtimeConfig.MaxConns != 1 || systemConfig.MaxConns != 1 ||
		runtimeConfig.MinConns != 1 || systemConfig.MinConns != 1 {
		t.Fatalf("unexpected two-connection split: runtime=%+v system=%+v",
			runtimeConfig, systemConfig)
	}
}

func TestOpenPoolsRejectsUnsafePoolConfigurationBeforeConnecting(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{
			name: "insufficient connection budget",
			cfg:  Config{MaxConns: 1, Password: "runtime", SystemPassword: "system"},
		},
		{
			name: "missing system password",
			cfg:  Config{MaxConns: 2, Password: "runtime"},
		},
		{
			name: "shared runtime and system password",
			cfg:  Config{MaxConns: 2, Password: "same", SystemPassword: "same"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pools, err := OpenPools(context.Background(), test.cfg)
			if err == nil {
				if pools != nil {
					pools.Close()
				}
				t.Fatal("OpenPools() unexpectedly accepted an unsafe configuration")
			}
			if pools != nil {
				pools.Close()
				t.Fatal("OpenPools() returned pools together with an error")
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

func TestOpenPoolsClosesRuntimePoolWhenSystemPoolFails(t *testing.T) {
	poolConfig, err := pgxpool.ParseConfig("postgres://bible_runtime:secret@127.0.0.1:5432/bible_test?sslmode=disable")
	if err != nil {
		t.Fatalf("parse test pool config: %v", err)
	}
	runtimePool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	if err != nil {
		t.Fatalf("create idle runtime pool: %v", err)
	}

	cfg := Config{
		User: "bible_runtime", Password: "runtime",
		SystemPassword: "system", MaxConns: 3, MinConns: 1,
	}
	calls := 0
	pools, openErr := openPoolsWith(context.Background(), cfg, func(_ context.Context, poolConfig Config) (*pgxpool.Pool, error) {
		calls++
		if calls == 1 {
			if poolConfig.User != "bible_runtime" {
				t.Fatalf("first pool user = %q, want bible_runtime", poolConfig.User)
			}
			return runtimePool, nil
		}
		if poolConfig.User != systemDatabaseUser {
			t.Fatalf("second pool user = %q, want %q", poolConfig.User, systemDatabaseUser)
		}
		return nil, errors.New("simulated system pool failure")
	})
	if openErr == nil || pools != nil {
		t.Fatalf("openPoolsWith() = (%v, %v), want an error and nil pools", pools, openErr)
	}
	if calls != 2 {
		t.Fatalf("pool opener calls = %d, want 2", calls)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	connection, acquireErr := runtimePool.Acquire(ctx)
	if acquireErr == nil {
		connection.Release()
		t.Fatal("runtime pool remained usable after system pool creation failed")
	}
}

func TestPoolsCloseIsNilSafe(t *testing.T) {
	var nilPools *Pools
	nilPools.Close()
	(&Pools{}).Close()
}
