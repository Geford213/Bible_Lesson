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

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
)

const appShutdownTimeout = 40 * time.Second

func runApplication(
	server *http.Server,
	cfg config.Config,
	logger *slog.Logger,
	pools *database.Pools,
	services *applicationServices,
	telegram telegramRuntime,
) error {
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	appCtx, cancelApp := context.WithCancel(signalCtx)
	defer cancelApp()

	componentErrors := make(chan error, 8)
	serverDone := startHTTPServer(server, cfg.HTTPAddr, logger, componentErrors)
	workers, err := startBackgroundWorkers(appCtx, cfg, pools, services, telegram, logger, componentErrors)
	if err != nil {
		// The HTTP server and some workers may already be running. Stop every
		// started consumer before run() closes the shared Redis and PostgreSQL
		// clients through its deferred cleanup.
		cancelApp()
		if cleanupErr := shutdownApplication(server, serverDone, workers); cleanupErr != nil {
			return errors.Join(
				fmt.Errorf("start background workers: %w", err),
				fmt.Errorf("clean up partial application startup: %w", cleanupErr),
			)
		}
		return err
	}

	var componentErr error
	select {
	case componentErr = <-componentErrors:
		logger.Error("один из компонентов завершился с ошибкой", "error", componentErr)
	case <-signalCtx.Done():
		logger.Info("получен сигнал завершения")
	}

	cancelApp()
	shutdownErr := shutdownApplication(server, serverDone, workers)

	if shutdownErr != nil {
		return fmt.Errorf("остановка приложения: %w", shutdownErr)
	}
	logger.Info("HTTP-сервер и Telegram-бот остановлены")
	return componentErr
}

func waitForComponent(ctx context.Context, done <-chan struct{}, shutdownErr *error) {
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
		if *shutdownErr == nil {
			*shutdownErr = ctx.Err()
		}
	}
}

func shutdownApplication(server *http.Server, serverDone <-chan struct{}, workers applicationWorkers) error {
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), appShutdownTimeout)
	defer cancelShutdown()

	var shutdownErr error
	if server != nil {
		shutdownErr = server.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			_ = server.Close()
		}
	}

	waitForComponent(shutdownCtx, serverDone, &shutdownErr)
	waitForComponent(shutdownCtx, workers.botDone, &shutdownErr)
	waitForComponent(shutdownCtx, workers.notificationBotDone, &shutdownErr)
	waitForComponent(shutdownCtx, workers.deliveryDone, &shutdownErr)
	waitForComponent(shutdownCtx, workers.staffNotificationDone, &shutdownErr)
	waitForComponent(shutdownCtx, workers.chapterWorkerDone, &shutdownErr)
	waitForComponent(shutdownCtx, workers.analyticsDone, &shutdownErr)

	return shutdownErr
}
