package database

import (
	"context"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
)

func TestOpenReturnsErrorWhenPostgresIsUnavailable(t *testing.T) {
	cfg := config.DatabaseConfig{
		Host: "127.0.0.1", Port: 1, Name: "bible_test",
		User: "bible_runtime", Password: "invalid", SSLMode: "disable",
		ConnectTimeout: 100 * time.Millisecond, MaxConns: 1, MinConns: 0,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	pool, err := Open(ctx, cfg)
	if err == nil {
		if pool != nil {
			pool.Close()
		}
		t.Fatal("Open() must fail when PostgreSQL is unavailable")
	}
	if pool != nil {
		pool.Close()
		t.Fatal("Open() returned a non-nil pool with an error")
	}
}
