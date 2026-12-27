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

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/config"
	handlers "github.com/Quantum103/Tele_arch/lessons_bot/internal/handlers"
	"github.com/Quantum103/Tele_arch/lessons_bot/internal/service"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

const componentShutdownTimeout = 25 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error("lessons bot runtime failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load lessons bot configuration: %w", err)
	}

	userHTTP, err := service.NewHTTPClient(cfg.UserServiceURL, cfg.InternalServiceToken, cfg.HTTPTimeout)
	if err != nil {
		return fmt.Errorf("configure User Service client: %w", err)
	}
	lessonsHTTP, err := service.NewHTTPClient(cfg.LessonsServiceURL, cfg.InternalServiceToken, cfg.HTTPTimeout)
	if err != nil {
		return fmt.Errorf("configure Lessons Service client: %w", err)
	}

	users := service.NewUserClient(userHTTP)
	lessons := service.NewLessonsClient(lessonsHTTP, users)
	telegramAPI := handlers.NewHTTPClient(cfg.TelegramBotToken)
	bot := handlers.NewBotWithChapterPublisherAndConversationsAndStudentReferrals(
		telegramAPI, users, lessons, lessons, logger, lessons, users, users,
	)
	if err := bot.SetWebAppURL(cfg.TelegramWebAppURL); err != nil {
		return fmt.Errorf("configure Telegram Web App URL: %w", err)
	}
	if err := bot.ConfigureUpdateWorkerPool(cfg.UpdateWorkers, cfg.UpdateQueueCapacity); err != nil {
		return fmt.Errorf("configure Telegram update workers: %w", err)
	}
	bot.SetUpdateDeduplicator(users)

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()

	mux := http.NewServeMux()
	mux.Handle("/health/live", servicehttp.LiveHandler("lessons_bot"))
	mux.Handle("/health/ready", servicehttp.ReadinessHandler("lessons_bot", func(r *http.Request) error {
		probeCtx, probeCancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer probeCancel()
		if err := userHTTP.CheckReady(probeCtx); err != nil {
			return fmt.Errorf("User Service is not ready: %w", err)
		}
		if err := lessonsHTTP.CheckReady(probeCtx); err != nil {
			return fmt.Errorf("Lessons Service is not ready: %w", err)
		}
		if _, err := telegramAPI.GetMe(probeCtx); err != nil {
			return fmt.Errorf("Telegram API is not ready: %w", err)
		}
		return nil
	}))

	botDone := make(chan error, 1)
	deliveryDone := make(chan error, 1)
	httpDone := make(chan error, 1)
	go func() { botDone <- bot.Run(ctx) }()
	deliveryWorker := handlers.NewStudentDeliveryWorker(users, telegramAPI, logger)
	go func() { deliveryDone <- deliveryWorker.Run(ctx) }()
	go func() { httpDone <- servicehttp.Run(ctx, cfg.HTTPAddr, mux) }()

	var shutdownReason string
	var finished <-chan error
	var fatalErr error
	select {
	case <-signalCtx.Done():
		shutdownReason = "signal"
	case err := <-botDone:
		finished = botDone
		fatalErr = componentExitError("student Telegram bot", err)
		shutdownReason = "bot_exit"
	case err := <-deliveryDone:
		finished = deliveryDone
		fatalErr = componentExitError("student Telegram delivery worker", err)
		shutdownReason = "delivery_worker_exit"
	case err := <-httpDone:
		finished = httpDone
		fatalErr = componentExitError("lessons bot HTTP server", err)
		shutdownReason = "http_exit"
	}

	logger.Info("shutting down lessons bot", "reason", shutdownReason)
	cancel()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), componentShutdownTimeout)
	defer waitCancel()
	for _, component := range []struct {
		name string
		done <-chan error
	}{
		{name: "student Telegram bot", done: botDone},
		{name: "student Telegram delivery worker", done: deliveryDone},
		{name: "lessons bot HTTP server", done: httpDone},
	} {
		if component.done == finished {
			continue
		}
		select {
		case err := <-component.done:
			if err != nil && !errors.Is(err, context.Canceled) && fatalErr == nil {
				fatalErr = fmt.Errorf("%s stopped during shutdown: %w", component.name, err)
			}
		case <-waitCtx.Done():
			return errors.Join(fatalErr, fmt.Errorf("lessons bot shutdown exceeded %s", componentShutdownTimeout))
		}
	}
	return fatalErr
}

func componentExitError(name string, err error) error {
	if err == nil {
		return fmt.Errorf("%s stopped unexpectedly", name)
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return fmt.Errorf("%s stopped: %w", name, err)
}
