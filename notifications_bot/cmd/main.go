package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/client"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/config"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/service"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

const componentShutdownTimeout = 25 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error("notifications bot runtime failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load notifications bot configuration: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	userService, err := client.NewUserServiceClient(cfg.UserServiceBaseURL, cfg.InternalServiceToken, cfg.WorkerID, 15*time.Second)
	if err != nil {
		return fmt.Errorf("initialize User Service client: %w", err)
	}
	conversationService, err := client.NewConversationServiceClient(cfg.ConversationServiceURL, cfg.InternalServiceToken, cfg.WorkerID, 15*time.Second)
	if err != nil {
		return fmt.Errorf("initialize conversation owner client: %w", err)
	}
	telegramAPI := telegram.NewHTTPClient(cfg.TelegramBotToken)
	sendGate := service.NewSendGate(cfg.MaxInflight)

	bot := service.NewNotificationBot(telegramAPI, userService, userService, userService, logger)
	staffWorker := service.NewStaffNotificationWorker(userService, telegramAPI, sendGate, logger)
	conversationWorker := service.NewConversationNotificationWorker(conversationService, telegramAPI, sendGate, cfg.PanelURL, logger)

	mux := http.NewServeMux()
	mux.Handle("/health/live", servicehttp.LiveHandler("notifications_bot"))
	mux.Handle("/health/ready", servicehttp.ReadinessHandler("notifications_bot", func(r *http.Request) error {
		checkCtx, checkCancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer checkCancel()
		if _, err := telegramAPI.GetMe(checkCtx); err != nil {
			return fmt.Errorf("Telegram API is not ready: %w", err)
		}
		if err := userService.CheckReady(checkCtx); err != nil {
			return fmt.Errorf("User Service is not ready: %w", err)
		}
		return conversationService.CheckReady(checkCtx)
	}))

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()

	errs := make(chan error, 4)
	var wg sync.WaitGroup
	runComponent := func(name string, fn func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := fn(ctx)
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				err = fmt.Errorf("%s stopped unexpectedly", name)
			}
			select {
			case errs <- fmt.Errorf("%s: %w", name, err):
			default:
			}
			cancel()
		}()
	}
	runComponent("notification Telegram bot", bot.Run)
	runComponent("staff event notification worker", staffWorker.Run)
	runComponent("conversation notification worker", conversationWorker.Run)
	runComponent("health server", func(ctx context.Context) error {
		return servicehttp.Run(ctx, cfg.HTTPAddr, mux)
	})

	var fatalErr error
	select {
	case <-signalCtx.Done():
	case fatalErr = <-errs:
		logger.Error("notifications bot component failed", "error", fatalErr)
	}
	cancel()

	allDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(allDone)
	}()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), componentShutdownTimeout)
	defer waitCancel()
	select {
	case <-allDone:
		return fatalErr
	case <-waitCtx.Done():
		return errors.Join(fatalErr, fmt.Errorf("notifications bot shutdown exceeded %s", componentShutdownTimeout))
	}
}
