package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Quantum103/Tele_arch/gateway/internal/config"
	"github.com/Quantum103/Tele_arch/gateway/internal/handlers"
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
	}, cfg.InternalToken, cfg.TrustedProxyCIDRs...)
	if err != nil {
		logger.Error("configure gateway routes", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runHTTPServer(ctx, cfg.HTTPAddr, proxy); err != nil {
		logger.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}

// runHTTPServer deliberately leaves ReadTimeout and WriteTimeout disabled for
// long-lived WebSocket sessions and streaming request/response bodies.
// ReadHeaderTimeout still bounds incomplete HTTP headers. ReverseProxy flushes
// streaming writes and handles WebSocket protocol upgrades.
func runHTTPServer(ctx context.Context, address string, handler http.Handler) error {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen on gateway address %q: %w", address, err)
	}
	server := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
		// ReadTimeout and WriteTimeout intentionally remain zero.
	}
	serveErrors := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErrors <- err
			return
		}
		serveErrors <- nil
	}()

	select {
	case err := <-serveErrors:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("gracefully shut down gateway HTTP server: %w", err)
		}
		if err := <-serveErrors; err != nil {
			return err
		}
		return nil
	}
}
