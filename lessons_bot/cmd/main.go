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

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/config"
	handlers "github.com/Quantum103/Tele_arch/lessons_bot/internal/handlers"
	"github.com/Quantum103/Tele_arch/lessons_bot/internal/service"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid lessons bot configuration", "error", err)
		os.Exit(2)
	}

	userHTTP, err := service.NewHTTPClient(cfg.UserServiceURL, cfg.InternalServiceToken, cfg.HTTPTimeout)
	if err != nil { logger.Error("configure User Service client", "error", err); os.Exit(2) }
	lessonsHTTP, err := service.NewHTTPClient(cfg.LessonsServiceURL, cfg.InternalServiceToken, cfg.HTTPTimeout)
	if err != nil { logger.Error("configure Lessons Service client", "error", err); os.Exit(2) }

	users := service.NewUserClient(userHTTP)
	lessons := service.NewLessonsClient(lessonsHTTP, users)
	telegramAPI := handlers.NewHTTPClient(cfg.TelegramBotToken)
	bot := handlers.NewBotWithChapterPublisherAndConversationsAndStudentReferrals(
		telegramAPI, users, lessons, lessons, logger, lessons, users, users,
	)
	if err := bot.SetWebAppURL(cfg.TelegramWebAppURL); err != nil {
		logger.Error("invalid Telegram Web App URL", "error", err)
		os.Exit(2)
	}
	if err := bot.ConfigureUpdateWorkerPool(cfg.UpdateWorkers, cfg.UpdateQueueCapacity); err != nil {
		logger.Error("invalid Telegram update worker settings", "error", err)
		os.Exit(2)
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
		if err := userHTTP.CheckReady(probeCtx); err != nil { return err }
		return lessonsHTTP.CheckReady(probeCtx)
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
	select {
	case <-signalCtx.Done():
		shutdownReason = "signal"
	case err := <-botDone:
		finished = botDone
		if err != nil { logger.Error("student Telegram bot stopped", "error", err) } else { logger.Error("student Telegram bot stopped unexpectedly") }
		shutdownReason = "bot_exit"
	case err := <-deliveryDone:
		finished = deliveryDone
		if err != nil { logger.Error("student Telegram delivery worker stopped", "error", err) } else { logger.Error("student Telegram delivery worker stopped unexpectedly") }
		shutdownReason = "delivery_worker_exit"
	case err := <-httpDone:
		finished = httpDone
		if err != nil { logger.Error("lessons bot HTTP server stopped", "error", err) } else { logger.Error("lessons bot HTTP server stopped unexpectedly") }
		shutdownReason = "http_exit"
	}
	logger.Info("shutting down lessons bot", "reason", shutdownReason)
	cancel()

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer waitCancel()
	for _, done := range []<-chan error{botDone, deliveryDone, httpDone} {
		if done == finished { continue }
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) { logger.Warn("component stopped with an error", "error", err) }
		case <-waitCtx.Done():
			logger.Warn("shutdown deadline reached")
			return
		}
	}
}
