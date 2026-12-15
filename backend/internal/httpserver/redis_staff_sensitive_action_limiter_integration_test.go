package httpserver

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestRedisStaffSensitiveActionLimiterSharesActionBudgetAcrossClients(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffSensitiveActionLimiter(clientA), NewRedisStaffSensitiveActionLimiter(clientB)
	staffID := time.Now().UnixNano()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for attempt := 0; attempt < staffSensitiveActionPolicies[staffActionCredentialReset].burst; attempt++ {
		if wait, allowed, err := limiterA.Allow(ctx, staffID, staffActionCredentialReset); err != nil || !allowed || wait != 0 {
			t.Fatalf("attempt %d: allowed=%v wait=%s err=%v", attempt+1, allowed, wait, err)
		}
	}
	if wait, allowed, err := limiterB.Allow(ctx, staffID, staffActionCredentialReset); err != nil || allowed || wait <= 0 {
		t.Fatalf("second Redis client should observe the exhausted bucket: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
}

func TestRedisStaffSensitiveActionLimiterFailsClosedWhenRedisIsUnavailable(t *testing.T) {
	t.Parallel()
	client := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", DialTimeout: 50 * time.Millisecond,
		ReadTimeout: 50 * time.Millisecond, WriteTimeout: 50 * time.Millisecond,
		MaxRetries: -1,
	})
	defer client.Close()
	limiter := NewRedisStaffSensitiveActionLimiter(client)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if _, allowed, err := limiter.Allow(ctx, 123, staffActionAccessControl); err == nil || allowed {
		t.Fatalf("unavailable Redis must fail closed: allowed=%v err=%v", allowed, err)
	}
}
