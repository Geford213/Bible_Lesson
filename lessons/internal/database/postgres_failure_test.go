package database

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestOpenPoolFailsPromptlyWhenPostgreSQLIsUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = OpenPool(ctx, fmt.Sprintf("postgres://test:test@%s/test?sslmode=disable", address), 1, "lessons_runtime", false)
	if err == nil {
		t.Fatal("OpenPool() succeeded although no PostgreSQL server was listening")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("PostgreSQL connection failure took %s; expected a bounded failure", elapsed)
	}
}
