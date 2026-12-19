package main

import (
	"context"
	"fmt"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/httpserver"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type applicationLimiters struct {
	login       httpserver.StaffLoginRateLimiter
	staffAction httpserver.StaffSensitiveActionRateLimiter
	miniApp     httpserver.MiniAppRequestRateLimiter
}

func openDatabasePools(cfg config.Config) (*database.Pools, error) {
	startupCtx, cancelStartup := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	pools, err := database.OpenPools(startupCtx, cfg.Database)
	cancelStartup()
	if err != nil {
		return nil, err
	}
	return pools, nil
}

func openRedisClient(cfg config.Config) (*redis.Client, error) {
	client := redis.NewClient(&redis.Options{
		Addr: cfg.Redis.Addr, Password: cfg.Redis.Password, DB: cfg.Redis.DB,
		DialTimeout: cfg.Redis.ConnectTimeout, ReadTimeout: 2 * time.Second,
		WriteTimeout: 2 * time.Second, PoolSize: 16, MinIdleConns: 2,
		PoolTimeout: time.Second, MaxRetries: -1,
	})
	redisCtx, cancelRedis := context.WithTimeout(context.Background(), cfg.Redis.ConnectTimeout)
	if err := client.Ping(redisCtx).Err(); err != nil {
		cancelRedis()
		_ = client.Close()
		return nil, fmt.Errorf("подключиться к Redis для лимитера входа: %w", err)
	}
	cancelRedis()
	return client, nil
}

func newApplicationLimiters(client *redis.Client) applicationLimiters {
	return applicationLimiters{
		login:       httpserver.NewRedisStaffLoginLimiter(client),
		staffAction: httpserver.NewRedisStaffSensitiveActionLimiter(client),
		miniApp:     httpserver.NewRedisMiniAppRequestRateLimiter(client),
	}
}

// Keep the pool type explicit at the API boundary to make the two trust domains clear.
var _ *pgxpool.Pool
