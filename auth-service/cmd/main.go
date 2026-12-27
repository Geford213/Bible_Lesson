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

	"github.com/Quantum103/Tele_arch/auth-service/internal/config"
	"github.com/Quantum103/Tele_arch/auth-service/internal/httpapi"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
	"github.com/redis/go-redis/v9"
)

func main() {
	const serviceName = "auth-service"
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid service configuration", "error", err)
		os.Exit(1)
	}

	redisClient := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddr, Password: cfg.RedisPassword, DB: cfg.RedisDB,
	})
	defer func() {
		if err := redisClient.Close(); err != nil {
			logger.Warn("close Redis client", "error", err)
		}
	}()

	handler := httpapi.NewHandler(nil, httpapi.Config{
		Logger: logger, CookieSecure: cfg.CookieSecure,
		InternalServiceToken: cfg.InternalServiceToken,
		TelegramBotToken: cfg.TelegramBotToken,
		MiniAppSessions: httpapi.NewRedisMiniAppSessionStore(redisClient),
		MiniAppRateLimiter: httpapi.NewRedisMiniAppRequestRateLimiter(redisClient),
		LoginLimiter: httpapi.NewRedisStaffLoginLimiter(redisClient),
		SensitiveActionLimiter: httpapi.NewRedisStaffSensitiveActionLimiter(redisClient),
		TrustedProxyCIDRs: cfg.TrustedProxyCIDRs,
	})

	mux := http.NewServeMux()
	mux.Handle("/health/live", servicehttp.LiveHandler(serviceName))
	mux.Handle("/health/ready", servicehttp.ReadinessHandler(serviceName, func(r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if cfg.InternalServiceToken == "" {
			return errors.New("INTERNAL_SERVICE_TOKEN is not configured")
		}
		if len(cfg.MFAEncryptionKey) != 32 {
			return errors.New("AUTH_MFA_ENCRYPTION_KEY is not configured")
		}
		if cfg.TelegramBotToken == "" {
			return errors.New("TELEGRAM_BOT_TOKEN is not configured")
		}
		if err := redisClient.Ping(ctx).Err(); err != nil {
			return err
		}
		// PostgreSQL-backed auth storage is intentionally not wired until the
		// separate database migration stage. Do not advertise readiness early.
		return errors.New("authentication persistence adapter is not configured")
	}))
	mux.Handle("/", handler)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := servicehttp.Run(ctx, cfg.HTTPAddr, mux); err != nil {
		logger.Error("service stopped", "service", serviceName, "error", err)
		os.Exit(1)
	}
}
