package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Quantum103/Tele_arch/importDOCX/internal/client"
	"github.com/Quantum103/Tele_arch/importDOCX/internal/config"
	"github.com/Quantum103/Tele_arch/importDOCX/internal/handlers"
	"github.com/Quantum103/Tele_arch/importDOCX/internal/ratelimit"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
	"github.com/redis/go-redis/v9"
)

func main() {
	const serviceName = "importDOCX"
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid service configuration", "error", err)
		os.Exit(1)
	}

	redisClient := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddr, Password: cfg.RedisPassword, DB: cfg.RedisDB,
		DialTimeout: 3 * time.Second, ReadTimeout: 2 * time.Second,
		WriteTimeout: 2 * time.Second, PoolSize: 8, MinIdleConns: 1,
		PoolTimeout: 2 * time.Second, MaxRetries: -1,
	})
	defer func() {
		if closeErr := redisClient.Close(); closeErr != nil {
			logger.Warn("close Redis client", "error", closeErr)
		}
	}()

	authClient, err := client.NewAuthClient(cfg.AuthServiceURL, cfg.InternalServiceToken, nil)
	if err != nil {
		logger.Error("configure Auth Service client", "error", err)
		os.Exit(1)
	}
	lessonsClient, err := client.NewLessonsClient(cfg.LessonsServiceURL, cfg.InternalServiceToken, nil)
	if err != nil {
		logger.Error("configure Lessons Service client", "error", err)
		os.Exit(1)
	}
	limiter := ratelimit.NewRedisLimiter(redisClient)

	mux := http.NewServeMux()
	mux.Handle("/health/live", servicehttp.LiveHandler(serviceName))
	mux.Handle("/health/ready", servicehttp.ReadinessHandler(serviceName, func(r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := redisClient.Ping(ctx).Err(); err != nil {
			return errors.New("Redis is unavailable")
		}
		if err := authClient.Ready(ctx); err != nil {
			return errors.New("Auth Service is not ready")
		}
		if err := lessonsClient.Ready(ctx); err != nil {
			return errors.New("Lessons Service is not ready")
		}
		return nil
	}))
	mux.Handle("/", handlers.New(authClient, lessonsClient, limiter, logger, cfg.TrustedProxyCIDRs))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := servicehttp.Run(ctx, cfg.HTTPAddr, mux); err != nil {
		logger.Error("service stopped", "service", serviceName, "error", err)
		if closeErr := redisClient.Close(); closeErr != nil {
			logger.Warn("close Redis client after server failure", "error", closeErr)
		}
		os.Exit(1)
	}
}
