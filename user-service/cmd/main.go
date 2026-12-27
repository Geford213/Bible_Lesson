package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

func main() {
	const serviceName = "user-service"
	address := os.Getenv("USER_SERVICE_HTTP_ADDR")
	if address == "" {
		address = ":8082"
	}

	mux := http.NewServeMux()
	mux.Handle("/health/live", servicehttp.LiveHandler(serviceName))
	mux.Handle("/health/ready", servicehttp.ReadyHandler(serviceName))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := servicehttp.Run(ctx, address, mux); err != nil {
		logger.Error("service stopped", "service", serviceName, "error", err)
		os.Exit(1)
	}
}
