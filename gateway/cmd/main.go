package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Quantum103/Tele_arch/gateway/internal/config"
	"github.com/Quantum103/Tele_arch/gateway/internal/handlers"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("load gateway config", "error", err)
		os.Exit(1)
	}
	proxy, err := handlers.NewProxy(handlers.Upstreams{
		Auth: cfg.AuthServiceURL, User: cfg.UserServiceURL,
		Lessons: cfg.LessonsURL, ImportDOCX: cfg.ImportDOCXURL,
	}, cfg.InternalToken)
	if err != nil {
		logger.Error("configure gateway routes", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := servicehttp.Run(ctx, cfg.HTTPAddr, proxy); err != nil {
		logger.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}
