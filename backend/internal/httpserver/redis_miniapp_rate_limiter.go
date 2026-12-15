package httpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

var miniAppRequestLimitScript = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
local ttl = redis.call('PTTL', KEYS[1])
return {count, ttl}
`)

// MiniAppRequestRateLimiter applies a shared per-Telegram-user limit.
type MiniAppRequestRateLimiter interface {
	Allow(context.Context, int64, string, int, time.Duration) (bool, time.Duration, error)
}

// RedisMiniAppRequestRateLimiter stores counters in Redis so limits are shared
// across backend instances. Redis errors are returned to the caller; callers
// must fail closed rather than treating an unavailable limiter as permission.
type RedisMiniAppRequestRateLimiter struct {
	client redis.UniversalClient
}

func NewRedisMiniAppRequestRateLimiter(client redis.UniversalClient) *RedisMiniAppRequestRateLimiter {
	return &RedisMiniAppRequestRateLimiter{client: client}
}

func (l *RedisMiniAppRequestRateLimiter) Allow(
	ctx context.Context,
	telegramID int64,
	scope string,
	limit int,
	window time.Duration,
) (bool, time.Duration, error) {
	if l == nil || l.client == nil {
		return false, 0, errors.New("Mini App rate limiter is not configured")
	}
	if telegramID <= 0 || !validMiniAppRateScope(scope) || limit < 1 || limit > 100000 ||
		window < time.Millisecond || window > time.Hour {
		return false, 0, errors.New("invalid Mini App rate limit parameters")
	}

	requestCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	key := miniAppRequestRateKey(telegramID, scope)
	raw, err := miniAppRequestLimitScript.Run(requestCtx, l.client, []string{key}, window.Milliseconds()).Result()
	if err != nil {
		return false, 0, fmt.Errorf("check Mini App request limit in Redis: %w", err)
	}
	values, ok := raw.([]interface{})
	if !ok || len(values) != 2 {
		return false, 0, errors.New("Redis Mini App rate limiter returned malformed result")
	}
	count, okCount := values[0].(int64)
	ttlMS, okTTL := values[1].(int64)
	if !okCount || !okTTL || count < 1 {
		return false, 0, errors.New("Redis Mini App rate limiter returned invalid values")
	}

	retryAfter := time.Duration(ttlMS) * time.Millisecond
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	return count <= int64(limit), retryAfter, nil
}

func miniAppRequestRateKey(telegramID int64, scope string) string {
	userDigest := sha256.Sum256([]byte(strconv.FormatInt(telegramID, 10)))
	return "miniapp-rate:v1:" + scope + ":" + hex.EncodeToString(userDigest[:])
}

func validMiniAppRateScope(scope string) bool {
	if len(scope) < 1 || len(scope) > 32 {
		return false
	}
	for _, char := range scope {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '-' {
			continue
		}
		return false
	}
	return true
}
