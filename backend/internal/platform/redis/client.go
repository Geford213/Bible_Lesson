package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Config contains technical Redis connection settings. Rate limiting, sessions,
// MFA and notification policies intentionally remain outside this package.
type Config struct {
	Addr           string
	Password       string
	DB             int
	ConnectTimeout time.Duration
}

const (
	defaultDialTimeout = 3 * time.Second
	defaultIOTimeout   = 2 * time.Second
	defaultPoolTimeout = time.Second
	defaultPoolSize    = 16
	defaultMinIdle     = 2
)

// Open creates a Redis client and verifies that Redis is reachable. If the
// initial health check fails, the newly created client is closed before return.
func Open(ctx context.Context, cfg Config) (*goredis.Client, error) {
	if ctx == nil {
		return nil, errors.New("open Redis client: context is nil")
	}
	if strings.TrimSpace(cfg.Addr) == "" {
		return nil, errors.New("open Redis client: address is required")
	}

	dialTimeout := cfg.ConnectTimeout
	if dialTimeout <= 0 {
		dialTimeout = defaultDialTimeout
	}

	client := goredis.NewClient(&goredis.Options{
		Addr:         cfg.Addr,
		Password:     cfg.Password,
		DB:           cfg.DB,
		DialTimeout:  dialTimeout,
		ReadTimeout:  defaultIOTimeout,
		WriteTimeout: defaultIOTimeout,
		PoolSize:     defaultPoolSize,
		MinIdleConns: defaultMinIdle,
		PoolTimeout:  defaultPoolTimeout,
		MaxRetries:   -1,
	})
	if err := Ping(ctx, client); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("connect to Redis: %w", err)
	}
	return client, nil
}

// Ping performs an explicit availability check against an existing Redis
// client. Errors are returned unchanged in meaning and wrapped with context.
func Ping(ctx context.Context, client goredis.UniversalClient) error {
	if ctx == nil {
		return errors.New("check Redis availability: context is nil")
	}
	if client == nil {
		return errors.New("check Redis availability: client is not configured")
	}
	if err := client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("Redis ping failed: %w", err)
	}
	return nil
}

// Close safely closes a Redis client, including a nil client.
func Close(client *goredis.Client) error {
	if client == nil {
		return nil
	}
	return client.Close()
}
