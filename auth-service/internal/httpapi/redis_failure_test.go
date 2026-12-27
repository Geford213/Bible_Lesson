package httpapi

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestRedisBackedLimitersFailClosedWhenRedisIsUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	client := redis.NewClient(&redis.Options{
		Addr: address, DialTimeout: 100 * time.Millisecond,
		ReadTimeout: 100 * time.Millisecond, WriteTimeout: 100 * time.Millisecond,
		PoolTimeout: 100 * time.Millisecond, MaxRetries: 0,
	})
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	allowed, _, err := NewRedisMiniAppRequestRateLimiter(client).Allow(ctx, 123, "profile", 10, time.Minute)
	if err == nil {
		t.Fatal("Mini App limiter accepted a request while Redis was unavailable")
	}
	if allowed {
		t.Fatal("Mini App limiter must fail closed when Redis is unavailable")
	}

	_, _, allowed, err = NewRedisStaffLoginLimiter(client).BeginPasswordAuthentication(ctx, "127.0.0.1", "student@example.test")
	if err == nil {
		t.Fatal("staff login limiter did not report Redis unavailability")
	}
	if allowed {
		t.Fatal("staff login limiter must not grant an attempt when Redis is unavailable")
	}
}
