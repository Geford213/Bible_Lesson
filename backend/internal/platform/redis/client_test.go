package redis

import (
	"context"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

func TestOpenFailsWhenRedisIsUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	client, err := Open(ctx, Config{
		Addr: "127.0.0.1:1", ConnectTimeout: 50 * time.Millisecond,
	})
	if err == nil {
		if client != nil {
			_ = client.Close()
		}
		t.Fatal("Open() must fail when Redis is unavailable")
	}
	if client != nil {
		_ = client.Close()
		t.Fatal("Open() returned a client together with an error")
	}
}

func TestPingFailsWhenRedisIsUnavailable(t *testing.T) {
	client := goredis.NewClient(&goredis.Options{
		Addr: "127.0.0.1:1", DialTimeout: 50 * time.Millisecond,
		ReadTimeout: 50 * time.Millisecond, WriteTimeout: 50 * time.Millisecond,
		MaxRetries: -1,
	})
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := Ping(ctx, client); err == nil {
		t.Fatal("Ping() must report an unavailable Redis server")
	}
}

func TestPingRejectsNilClient(t *testing.T) {
	if err := Ping(context.Background(), nil); err == nil {
		t.Fatal("Ping() must reject a nil Redis client")
	}
}

func TestCloseAcceptsNilClient(t *testing.T) {
	if err := Close(nil); err != nil {
		t.Fatalf("Close(nil) returned an error: %v", err)
	}
}
