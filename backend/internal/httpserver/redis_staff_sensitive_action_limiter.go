package httpserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

var staffSensitiveActionRateLimitScript = redis.NewScript(`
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
  return {0, math.max(global_wait, action_wait)}
end

global_tokens = global_tokens - 1
action_tokens = action_tokens - 1
save(KEYS[1], global_tokens, global_updated, global_ttl_ms)
save(KEYS[2], action_tokens, action_updated, action_ttl_ms)
return {1, 0}
`)

type RedisStaffSensitiveActionLimiter struct {
	client redis.UniversalClient
}

func NewRedisStaffSensitiveActionLimiter(client redis.UniversalClient) *RedisStaffSensitiveActionLimiter {
	return &RedisStaffSensitiveActionLimiter{client: client}
}

func (l *RedisStaffSensitiveActionLimiter) Ping(ctx context.Context) error {
	if l == nil || l.client == nil {
		return errors.New("Redis staff sensitive action limiter client is not configured")
	}
	return l.client.Ping(ctx).Err()
}

func (l *RedisStaffSensitiveActionLimiter) Allow(
	ctx context.Context,
	staffID int64,
	action string,
) (time.Duration, bool, error) {
	if l == nil || l.client == nil {
		return 0, false, errors.New("Redis staff sensitive action limiter client is not configured")
	}
	if ctx == nil {
		return 0, false, errors.New("Redis staff sensitive action limiter requires a context")
	}
	if staffID <= 0 {
		return 0, false, errors.New("staff sensitive action limiter requires a valid staff ID")
	}
	policy, exists := staffSensitiveActionPolicies[action]
	if !exists {
		return 0, false, errors.New("unknown staff sensitive action category")
	}

	// Both keys share a Redis Cluster hash slot and are evaluated atomically.
	prefix := fmt.Sprintf("bible:staff-sensitive-action:v1:{%d}", staffID)
	globalKey := prefix + ":global"
	actionKey := prefix + ":" + action
	globalTTL := time.Duration(staffSensitiveActionGlobalBurst*2) * staffSensitiveActionGlobalRefill
	actionTTL := time.Duration(policy.burst*2) * policy.refillPeriod

	result, err := staffSensitiveActionRateLimitScript.Run(
		ctx,
		l.client,
		[]string{globalKey, actionKey},
		staffSensitiveActionGlobalBurst,
		staffSensitiveActionGlobalRefill.Milliseconds(),
		policy.burst,
		policy.refillPeriod.Milliseconds(),
		globalTTL.Milliseconds(),
		actionTTL.Milliseconds(),
	).Result()
	if err != nil {
		return 0, false, fmt.Errorf("reserve staff sensitive action rate limit: %w", err)
	}

	values, ok := result.([]interface{})
	if !ok || len(values) != 2 {
		return 0, false, errors.New("Redis returned an invalid staff sensitive action rate-limit result")
	}
	allowedValue, err := redisRateLimitInteger(values[0])
	if err != nil {
		return 0, false, err
	}
	retryAfterMillis, err := redisRateLimitInteger(values[1])
	if err != nil {
		return 0, false, err
	}
	if allowedValue == 1 {
		return 0, true, nil
	}
	if retryAfterMillis < 1 {
		retryAfterMillis = 1000
	}
	return time.Duration(retryAfterMillis) * time.Millisecond, false, nil
}

func redisRateLimitInteger(value interface{}) (int64, error) {
	switch typed := value.(type) {
	case int64:
		return typed, nil
	case int:
		return int64(typed), nil
	case string:
		return strconv.ParseInt(typed, 10, 64)
	case []byte:
		return strconv.ParseInt(string(typed), 10, 64)
	default:
		return 0, fmt.Errorf("Redis returned an unexpected rate-limit value of type %T", value)
	}
}
