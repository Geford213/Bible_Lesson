package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/bootstrapadmin"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

func runBootstrapAdminPasswordOnce() error {
	return bootstrapadmin.ConsumeInitialPasswordFile(
		os.Getenv("BOOTSTRAP_ADMIN_PASSWORD_OUTPUT_FILE"), os.Stdout,
	)
}

func ensureInitialAdministrator(cfg config.Config, runtimePool *pgxpool.Pool, logger *slog.Logger) error {
	bootstrapCtx, cancelBootstrap := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	bootstrapResult, err := bootstrapadmin.EnsureInitialAdministrator(
		bootstrapCtx,
		runtimePool,
		os.Getenv("BOOTSTRAP_ADMIN_EMAIL"),
		os.Getenv("BOOTSTRAP_ADMIN_PASSWORD"),
		os.Getenv("BOOTSTRAP_ADMIN_PASSWORD_OUTPUT_FILE"),
	)
	cancelBootstrap()
	if err != nil {
		return fmt.Errorf("инициализировать первого администратора: %w", err)
	}

	logBootstrapResult(logger, bootstrapResult)
	return nil
}

// logBootstrapResult deliberately records only non-secret bootstrap metadata.
func logBootstrapResult(logger *slog.Logger, result bootstrapadmin.Result) {
	if logger == nil {
		return
	}
	if !result.Created {
		logger.Info("первоначальная регистрация администратора пропущена: активный администратор уже существует")
		return
	}
	if result.PasswordFileReady {
		logger.Warn("создан первый администратор; начальный пароль сохранён вне логов. Получите его один раз командой docker compose run --rm --no-deps backend bootstrap-admin-password-once и сразу сохраните в менеджере паролей",
			"email", result.Email,
		)
		return
	}
	logger.Info("создан первый администратор с паролем из BOOTSTRAP_ADMIN_PASSWORD; пароль не выводится в логи",
		"email", result.Email,
	)
}
