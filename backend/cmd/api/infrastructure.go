package main

import (
	"context"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/httpserver"
	platformredis "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/redis"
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
	redisCtx, cancelRedis := context.WithTimeout(context.Background(), cfg.Redis.ConnectTimeout)
	defer cancelRedis()

	client, err := platformredis.Open(redisCtx, platformredis.Config{
		Addr:           cfg.Redis.Addr,
		Password:       cfg.Redis.Password,
		DB:             cfg.Redis.DB,
		ConnectTimeout: cfg.Redis.ConnectTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("подключиться к Redis для лимитера входа: %w", err)
	}
	return client, nil
}

func newApplicationLimiters(client *redis.Client) applicationLimiters {
	return applicationLimiters{
		login:       httpserver.NewRedisStaffLoginLimiter(client),
		staffAction: httpserver.NewRedisStaffSensitiveActionLimiter(client),
		miniApp:     httpserver.NewRedisMiniAppRequestRateLimiter(client),
	}
}
