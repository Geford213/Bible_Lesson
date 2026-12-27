package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisLimiter struct {
	client redis.UniversalClient
	script *redis.Script
}

func NewRedisLimiter(client redis.UniversalClient) *RedisLimiter {
	script := redis.NewScript(
		"local clock = redis.call('TIME')\n" +
			"local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)\n" +
			"local function refill(key, capacity, period)\n" +
			"  local values = redis.call('HMGET', key, 'tokens', 'timestamp')\n" +
			"  local tokens = tonumber(values[1]) or capacity\n" +
			"  local timestamp = tonumber(values[2]) or now\n" +
			"  if now > timestamp then tokens = math.min(capacity, tokens + ((now - timestamp) / period)); timestamp = now end\n" +
			"  redis.call('HSET', key, 'tokens', tokens, 'timestamp', timestamp)\n" +
			"  redis.call('EXPIRE', key, 86400)\n" +
			"  return tokens\n" +
			"end\n" +
			"local globalTokens = refill(KEYS[1], tonumber(ARGV[2]), tonumber(ARGV[3]))\n" +
			"local actionTokens = refill(KEYS[2], tonumber(ARGV[4]), tonumber(ARGV[5]))\n" +
			"if globalTokens < 1 or actionTokens < 1 then\n" +
			"  local globalWait = 0; local actionWait = 0\n" +
			"  if globalTokens < 1 then globalWait = math.ceil((1-globalTokens)*tonumber(ARGV[3])) end\n" +
			"  if actionTokens < 1 then actionWait = math.ceil((1-actionTokens)*tonumber(ARGV[5])) end\n" +
			"  return math.max(globalWait, actionWait)\n" +
			"end\n" +
			"redis.call('HINCRBYFLOAT', KEYS[1], 'tokens', -1)\n" +
			"redis.call('HINCRBYFLOAT', KEYS[2], 'tokens', -1)\n" +
			"return 0\n",
	)
	return &RedisLimiter{client: client, script: script}
}

// Allow mirrors the legacy content_write policy: global burst 30/refill 2s,
// and content_write burst 20/refill 3s. Both buckets are updated atomically.
func (l *RedisLimiter) Allow(ctx context.Context, staffID int64) (time.Duration, error) {
	if l == nil || l.client == nil || l.script == nil || staffID <= 0 {
		return 0, errors.New("staff rate limiter is not configured")
	}
	globalKey := fmt.Sprintf("telearch:staff:{%d}:global", staffID)
	actionKey := fmt.Sprintf("telearch:staff:{%d}:content_write", staffID)
	retryMS, err := l.script.Run(ctx, l.client, []string{globalKey, actionKey},
		30, 2000, 20, 3000).Int64()
	if err != nil {
		return 0, err
	}
	if retryMS <= 0 {
		return 0, nil
	}
	seconds := int64(math.Ceil(float64(retryMS) / 1000))
	if seconds < 1 {
		seconds = 1
	}
	return time.Duration(seconds) * time.Second, nil
}

func (l *RedisLimiter) Ping(ctx context.Context) error {
	if l == nil || l.client == nil {
		return errors.New("Redis rate limiter is not configured")
	}
	return l.client.Ping(ctx).Err()
}

func RetryAfterHeader(wait time.Duration) string {
	seconds := int64(math.Ceil(wait.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	return strconv.FormatInt(seconds, 10)
}
