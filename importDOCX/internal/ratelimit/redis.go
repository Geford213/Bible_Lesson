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

var staffSensitiveActionRateLimitScript = redis.NewScript(\`
local redis_time = redis.call('TIME')
local now = tonumber(redis_time[1]) * 1000 + math.floor(tonumber(redis_time[2]) / 1000)

local function refill(key, burst, refill_ms)
  local raw_tokens = redis.call('HGET', key, 'tokens')
  local raw_updated = redis.call('HGET', key, 'updated_ms')
  local tokens = tonumber(raw_tokens)
  local updated = tonumber(raw_updated)

  if not tokens or not updated then
    tokens = burst
    updated = now
  elseif now > updated then
    tokens = math.min(burst, tokens + ((now - updated) / refill_ms))
    updated = now
  end
  return tokens, updated
end

local function save(key, tokens, updated, ttl_ms)
  redis.call('HSET', key, 'tokens', tokens, 'updated_ms', updated)
  redis.call('PEXPIRE', key, ttl_ms)
end

local global_burst = tonumber(ARGV[1])
local global_refill_ms = tonumber(ARGV[2])
local action_burst = tonumber(ARGV[3])
local action_refill_ms = tonumber(ARGV[4])
local global_ttl_ms = tonumber(ARGV[5])
local action_ttl_ms = tonumber(ARGV[6])

local global_tokens, global_updated = refill(KEYS[1], global_burst, global_refill_ms)
local action_tokens, action_updated = refill(KEYS[2], action_burst, action_refill_ms)

local global_wait = 0
local action_wait = 0
if global_tokens < 1 then
  global_wait = math.ceil((1 - global_tokens) * global_refill_ms)
end
if action_tokens < 1 then
  action_wait = math.ceil((1 - action_tokens) * action_refill_ms)
end

if global_wait > 0 or action_wait > 0 then
  save(KEYS[1], global_tokens, global_updated, global_ttl_ms)
  save(KEYS[2], action_tokens, action_updated, action_ttl_ms)
  return math.max(global_wait, action_wait)
end

global_tokens = global_tokens - 1
action_tokens = action_tokens - 1
save(KEYS[1], global_tokens, global_updated, global_ttl_ms)
save(KEYS[2], action_tokens, action_updated, action_ttl_ms)
return 0
\`)

type RedisLimiter struct {
	client redis.UniversalClient
}

func NewRedisLimiter(client redis.UniversalClient) *RedisLimiter {
	return &RedisLimiter{client: client}
}

// Allow uses the same keys and bucket representation as Auth Service's
// RedisStaffSensitiveActionLimiter, so global staff limits stay shared across
// both services. The content_write policy is burst 20/refill 3 seconds.
func (l *RedisLimiter) Allow(ctx context.Context, staffID int64) (time.Duration, error) {
	if l == nil || l.client == nil || staffID <= 0 {
		return 0, errors.New("staff rate limiter is not configured")
	}

	prefix := fmt.Sprintf("bible:staff-sensitive-action:v1:{%d}", staffID)
	globalKey := prefix + ":global"
	actionKey := prefix + ":content_write"
	retryAfterMillis, err := staffSensitiveActionRateLimitScript.Run(
		ctx,
		l.client,
		[]string{globalKey, actionKey},
		30,
		(2 * time.Second).Milliseconds(),
		20,
		(3 * time.Second).Milliseconds(),
		(30 * 2 * time.Second).Milliseconds(),
		(20 * 2 * 3 * time.Second).Milliseconds(),
	).Int64()
	if err != nil {
		return 0, fmt.Errorf("reserve staff content-write rate limit: %w", err)
	}
	if retryAfterMillis <= 0 {
		return 0, nil
	}
	return time.Duration(retryAfterMillis) * time.Millisecond, nil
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
