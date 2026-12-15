package httpserver

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRedisMiniAppRateLimiterSharesCountersAcrossClients(t *testing.T) {
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA := NewRedisMiniAppRequestRateLimiter(clientA)
	limiterB := NewRedisMiniAppRequestRateLimiter(clientB)
	userID := time.Now().UnixNano()
	scope := fmt.Sprintf("it-%d", userID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for attempt := 0; attempt < 2; attempt++ {
		allowed, _, err := limiterA.Allow(ctx, userID, scope, 2, time.Minute)
		if err != nil || !allowed {
			t.Fatalf("attempt %d: allowed=%v err=%v", attempt+1, allowed, err)
		}
	}
	allowed, retryAfter, err := limiterB.Allow(ctx, userID, scope, 2, time.Minute)
	if err != nil || allowed || retryAfter <= 0 {
		t.Fatalf("separate Redis client should observe the user limit: allowed=%v retry=%s err=%v", allowed, retryAfter, err)
	}

	otherAllowed, _, err := limiterB.Allow(ctx, userID+1, scope, 2, time.Minute)
	if err != nil || !otherAllowed {
		t.Fatalf("different Telegram user should have an independent bucket: allowed=%v err=%v", otherAllowed, err)
	}
}

func TestMiniAppRateLimitRedisKeyDoesNotExposeTelegramID(t *testing.T) {
	const userID int64 = 123456789
	key := miniAppRequestRateKey(userID, "read")
	if strings.Contains(key, fmt.Sprint(userID)) {
		t.Fatalf("Redis key exposes Telegram ID: %q", key)
	}
	if !strings.HasPrefix(key, "miniapp-rate:v1:read:") {
		t.Fatalf("unexpected Redis key format: %q", key)
	}
}

func TestMiniAppRateLimitScopeValidation(t *testing.T) {
	if validMiniAppRateScope("bad scope") {
		t.Fatal("scope with spaces must be rejected")
	}
	if validMiniAppRateScope("read:all") {
		t.Fatal("scope with separators must be rejected")
	}
	if !validMiniAppRateScope("conversation-write") {
		t.Fatal("expected valid internal scope to be accepted")
	}
}
