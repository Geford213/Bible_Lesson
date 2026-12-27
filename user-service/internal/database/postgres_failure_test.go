package database

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/user-service/internal/config"
)

func TestOpenFailsPromptlyWhenPostgreSQLIsUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	var port uint16
	for _, r := range portText {
		port = port*10 + uint16(r-'0')
	}

	cfg := config.DatabaseConfig{
		Host: "127.0.0.1", Port: port, Name: "test",
		User: "bible_runtime", Password: "runtime-secret",
		SystemPassword: "system-secret", SSLMode: "disable",
		ConnectTimeout: 250 * time.Millisecond, MaxConns: 3, MinConns: 1,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	started := time.Now()
	pools, err := Open(ctx, cfg)
	if pools != nil {
		pools.Close()
	}
	if err == nil {
		t.Fatal("Open() succeeded although no PostgreSQL server was listening")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("PostgreSQL startup failure took %s; expected a bounded failure", elapsed)
	}
}
