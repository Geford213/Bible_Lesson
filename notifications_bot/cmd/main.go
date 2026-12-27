package main

import (
	"context"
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

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("invalid notifications bot configuration", "error", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	userService, err := client.NewUserServiceClient(cfg.UserServiceBaseURL, cfg.InternalServiceToken, cfg.WorkerID, 15*time.Second)
	if err != nil {
		logger.Error("could not initialize User Service client", "error", err)
		os.Exit(1)
	}
	conversationService, err := client.NewConversationServiceClient(cfg.ConversationServiceURL, cfg.InternalServiceToken, cfg.WorkerID, 15*time.Second)
	if err != nil {
		logger.Error("could not initialize conversation owner client", "error", err)
		os.Exit(1)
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
			return err
		}
		if err := userService.CheckReady(checkCtx); err != nil {
			return err
		}
		return conversationService.CheckReady(checkCtx)
	}))

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()

	errs := make(chan error, 4)
	var wg sync.WaitGroup
	run := func(name string, fn func(context.Context) error) {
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
	run("notification Telegram bot", bot.Run)
	run("staff event notification worker", staffWorker.Run)
	run("conversation notification worker", conversationWorker.Run)
	run("health server", func(ctx context.Context) error {
		return servicehttp.Run(ctx, cfg.HTTPAddr, mux)
	})

	select {
	case <-signalCtx.Done():
	case err := <-errs:
		logger.Error("notifications bot component failed", "error", err)
		stop()
	}
	cancel()
	wg.Wait()
	logger.Info("notifications bot stopped")
}
