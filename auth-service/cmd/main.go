package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/config"
	"github.com/Quantum103/Tele_arch/auth-service/internal/httpapi"
	"github.com/Quantum103/Tele_arch/auth-service/internal/repo"
	"github.com/Quantum103/Tele_arch/auth-service/internal/service"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
	"github.com/jackc/pgx/v5/pgxpool"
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
		DialTimeout: 3 * time.Second, ReadTimeout: 2 * time.Second,
		WriteTimeout: 2 * time.Second, PoolTimeout: 2 * time.Second,
		PoolSize: 16, MinIdleConns: 1, MaxRetries: 2,
	})
	defer func() {
		if err := redisClient.Close(); err != nil {
			logger.Warn("close Redis client", "error", err)
		}
	}()

	var databasePool *pgxpool.Pool
	if cfg.DatabaseURL != "" {
		poolConfig, configErr := pgxpool.ParseConfig(cfg.DatabaseURL)
		if configErr != nil {
			logger.Error("invalid AUTH_DATABASE_URL; database readiness will remain false", "error", configErr)
		} else {
			poolConfig.MaxConns = 10
			poolConfig.MinConns = 1
			if poolConfig.ConnConfig.RuntimeParams == nil {
				poolConfig.ConnConfig.RuntimeParams = make(map[string]string)
			}
			// Keep name resolution inside the Auth owner schema; all application
			// relations are still schema-qualified in repository SQL.
			poolConfig.ConnConfig.RuntimeParams["search_path"] = "pg_catalog, auth"
			poolConfig.ConnConfig.ConnectTimeout = 5 * time.Second
			databasePool, err = pgxpool.NewWithConfig(context.Background(), poolConfig)
			if err != nil {
				logger.Error("cannot create authentication PostgreSQL pool; database readiness will remain false", "error", err)
				databasePool = nil
			}
		}
	} else {
		logger.Warn("AUTH_DATABASE_URL is not configured; database readiness will remain false")
	}
	if databasePool != nil {
		defer databasePool.Close()
	}

	authStore := repo.NewStaffAuthRepository(databasePool)
	baseAuthService := service.NewStaffAuthService(authStore)
	if err := baseAuthService.ConfigureActorContextSigningKey(cfg.ActorContextKey, cfg.ActorContextKeyID); err != nil {
		logger.Error("cannot configure Auth actor RLS context signer", "error", err)
		os.Exit(1)
	}
	if databasePool != nil {
		bootstrapCtx, bootstrapCancel := context.WithTimeout(context.Background(), 15*time.Second)
		created, bootstrapErr := baseAuthService.EnsureBootstrapAdministrator(
			bootstrapCtx, cfg.InitialAdminEmail, cfg.InitialAdminPassword,
		)
		bootstrapCancel()
		if bootstrapErr != nil {
			logger.Error("initial administrator bootstrap failed", "error", bootstrapErr)
			os.Exit(1)
		}
		if created {
			logger.Info("initial administrator created from environment; MFA enrollment is required on first login")
		}
	} else {
		logger.Warn("initial administrator bootstrap skipped because Auth PostgreSQL is unavailable")
	}
	var authAPI httpapi.AuthAPI = baseAuthService
	if len(cfg.MFAEncryptionKey) == 32 {
		mfaAPI, mfaErr := service.NewStaffAuthServiceWithMFA(authStore, cfg.MFAEncryptionKey)
		if mfaErr != nil {
			logger.Error("cannot initialize MFA-capable staff authentication service", "error", mfaErr)
		} else if mfaErr = mfaAPI.ConfigureActorContextSigningKey(cfg.ActorContextKey, cfg.ActorContextKeyID); mfaErr != nil {
			logger.Error("cannot configure MFA Auth actor RLS context signer", "error", mfaErr)
			os.Exit(1)
		} else {
			authAPI = mfaAPI
		}
	}

	handler := httpapi.NewHandler(authAPI, httpapi.Config{
		Logger: logger, CookieSecure: cfg.CookieSecure,
		InternalServiceTokens: cfg.InternalServiceTokens,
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
		if err := servicehttp.ValidateInternalServiceTokens(cfg.InternalServiceTokens); err != nil {
			return fmt.Errorf("internal peer credentials: %w", err)
		}
		if len(cfg.MFAEncryptionKey) != 32 {
			return errors.New("AUTH_MFA_ENCRYPTION_KEY is not configured")
		}
		if cfg.TelegramBotToken == "" {
			return errors.New("TELEGRAM_BOT_TOKEN is not configured")
		}
		if cfg.DatabaseURL == "" {
			return errors.New("AUTH_DATABASE_URL is not configured")
		}
		if err := authStore.CheckReady(ctx); err != nil {
			return err
		}
		if err := redisClient.Ping(ctx).Err(); err != nil {
			return err
		}
		return nil
	}))
	mux.Handle("/", handler)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := servicehttp.Run(ctx, cfg.HTTPAddr, mux); err != nil {
		logger.Error("service stopped", "service", serviceName, "error", err)
		if databasePool != nil {
			databasePool.Close()
		}
		if closeErr := redisClient.Close(); closeErr != nil {
			logger.Warn("close Redis client after server failure", "error", closeErr)
		}
		os.Exit(1)
	}
}
