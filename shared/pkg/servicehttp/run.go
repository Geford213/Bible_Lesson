package servicehttp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func Run(ctx context.Context, address string, handler http.Handler) error {
	address = strings.TrimSpace(address)
	if address == "" {
		return fmt.Errorf("HTTP listen address is required")
	}
	if handler == nil {
		return fmt.Errorf("HTTP handler is required")
	}

	server := &http.Server{
		Addr: address, Handler: handler,
		// Bound slow request bodies without imposing the short header deadline on large DOCX uploads.
		ReadTimeout: 60 * time.Second, ReadHeaderTimeout: 5 * time.Second,
		// WriteTimeout is intentionally disabled: HTTP streaming and protocol
		// upgrades must not be terminated by a fixed response-write deadline.
		// Long-running handlers and clients enforce operation-specific contexts.
		IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}
	serveErrors := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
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
			return fmt.Errorf("gracefully shut down HTTP server: %w", err)
		}
		if err := <-serveErrors; err != nil {
			return err
		}
		return nil
	}
}
