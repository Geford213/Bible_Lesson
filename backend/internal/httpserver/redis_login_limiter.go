package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	staffLoginInFlightTTL      = 2 * time.Minute
	staffLoginOutcomeRecordTTL = time.Hour
)

var beginStaffLoginScript = redis.NewScript(`
local redis_time = redis.call('TIME')
local now = tonumber(redis_time[1]) * 1000 + math.floor(tonumber(redis_time[2]) / 1000)
local attempt = ARGV[1]
local ip_limit = tonumber(ARGV[2])
local ip_window_ms = tonumber(ARGV[3])
local account_ip_limit = tonumber(ARGV[4])
local account_ip_window_ms = tonumber(ARGV[5])
local account_global_limit = tonumber(ARGV[6])
local ip_concurrency = tonumber(ARGV[7])
local account_ip_concurrency = tonumber(ARGV[8])
local account_global_concurrency = tonumber(ARGV[9])
local in_flight_ttl_ms = tonumber(ARGV[10])
local account_global_block_ms = tonumber(ARGV[11])
local delay_after_five_ms = tonumber(ARGV[12])
local delay_after_ten_ms = tonumber(ARGV[13])
local delay_after_fifteen_ms = tonumber(ARGV[14])
local account_scoped = tonumber(ARGV[15]) == 1
local shared_mfa = tonumber(ARGV[16]) == 1
local include_ip = tonumber(ARGV[17]) == 1

local global_failures_key = KEYS[3]
local global_in_flight_key = KEYS[6]
local global_block_key = KEYS[7]
if shared_mfa then
  global_failures_key = KEYS[8]
  global_in_flight_key = KEYS[9]
  global_block_key = KEYS[10]
end

local global_failures = 0
local progressive_delay_ms = 0
if account_scoped then
  -- Only second-factor failures start an account cooldown. Password failures
  -- are throttled progressively but never lock the account out.
  if shared_mfa then
    local block_ttl = redis.call('PTTL', global_block_key)
    if block_ttl == -1 then
      -- Repair an unexpected non-expiring block instead of allowing a permanent lockout.
      redis.call('PEXPIRE', global_block_key, account_global_block_ms)
      block_ttl = redis.call('PTTL', global_block_key)
    end
    if block_ttl > 0 then
      return {0, block_ttl, 0}
    end
  end

  global_failures = tonumber(redis.call('GET', global_failures_key) or '0')
  if shared_mfa then
    if global_failures >= 15 then
      progressive_delay_ms = delay_after_fifteen_ms
    elseif global_failures >= 10 then
      progressive_delay_ms = delay_after_ten_ms
    elseif global_failures >= 5 then
      progressive_delay_ms = delay_after_five_ms
    end
    if global_failures >= account_global_limit then
      redis.call('SET', global_block_key, '1', 'PX', account_global_block_ms, 'NX')
      block_ttl = redis.call('PTTL', global_block_key)
      if block_ttl < 1 then block_ttl = account_global_block_ms end
      return {0, block_ttl, 0}
    end
  else
    -- Password attempts are throttled progressively but never account-locked.
    if global_failures >= 15 then
      progressive_delay_ms = delay_after_fifteen_ms
    elseif global_failures >= 10 then
      progressive_delay_ms = delay_after_ten_ms
    elseif global_failures >= 5 then
      progressive_delay_ms = delay_after_five_ms
    end
  end
end

local wait_ms = 0
local checks = {}
if include_ip then table.insert(checks, {KEYS[1], ip_limit}) end
if account_scoped then
  table.insert(checks, {KEYS[2], account_ip_limit})
end
for _, check in ipairs(checks) do
  local failures = tonumber(redis.call('GET', check[1]) or '0')
  if failures >= check[2] then
    local ttl = redis.call('PTTL', check[1])
    if ttl < 1 then ttl = 1000 end
    if ttl > wait_ms then wait_ms = ttl end
  end
end
if wait_ms > 0 then return {0, wait_ms, 0} end

if include_ip then redis.call('ZREMRANGEBYSCORE', KEYS[4], '-inf', now) end
if account_scoped then
  redis.call('ZREMRANGEBYSCORE', KEYS[5], '-inf', now)
  redis.call('ZREMRANGEBYSCORE', KEYS[6], '-inf', now)
  if shared_mfa then
    redis.call('ZREMRANGEBYSCORE', KEYS[9], '-inf', now)
  end
end
if account_scoped then
  local global_in_flight = redis.call('ZCARD', global_in_flight_key)
  -- Count in-flight reservations against the global attempt budget so parallel
  -- requests cannot pass while their failure results are still being verified.
  if shared_mfa and global_failures + global_in_flight >= account_global_limit then return {0, 1000, 0} end
  if redis.call('ZCARD', KEYS[5]) >= account_ip_concurrency then return {0, 1000, 0} end
  if global_in_flight >= account_global_concurrency then return {0, 1000, 0} end
end
if include_ip and redis.call('ZCARD', KEYS[4]) >= ip_concurrency then return {0, 1000, 0} end

if include_ip then
  redis.call('ZADD', KEYS[4], now + in_flight_ttl_ms, attempt)
  redis.call('PEXPIRE', KEYS[4], in_flight_ttl_ms * 2)
end
if account_scoped then
  redis.call('ZADD', KEYS[5], now + in_flight_ttl_ms, attempt)
  redis.call('PEXPIRE', KEYS[5], in_flight_ttl_ms * 2)
  redis.call('ZADD', KEYS[6], now + in_flight_ttl_ms, attempt)
  redis.call('PEXPIRE', KEYS[6], in_flight_ttl_ms * 2)
  if shared_mfa then
    redis.call('ZADD', KEYS[9], now + in_flight_ttl_ms, attempt)
    redis.call('PEXPIRE', KEYS[9], in_flight_ttl_ms * 2)
  end
end
return {1, 0, progressive_delay_ms}
`)

var finishStaffLoginScript = redis.NewScript(`
local attempt = ARGV[1]
local outcome = ARGV[2]
local ip_window_ms = tonumber(ARGV[3])
local account_ip_window_ms = tonumber(ARGV[4])
local account_global_window_ms = tonumber(ARGV[5])
local account_global_limit = tonumber(ARGV[6])
local account_global_block_ms = tonumber(ARGV[7])
local outcome_record_ttl_ms = tonumber(ARGV[8])
local account_scoped = tonumber(ARGV[9]) == 1
local shared_mfa = tonumber(ARGV[10]) == 1
local include_ip = tonumber(ARGV[11]) == 1

if include_ip then redis.call('ZREM', KEYS[4], attempt) end
if account_scoped then
  redis.call('ZREM', KEYS[5], attempt)
  redis.call('ZREM', KEYS[6], attempt)
  if shared_mfa then redis.call('ZREM', KEYS[9], attempt) end
end

if outcome == 'failure' then
  local recorded = redis.call('SET', KEYS[11], 'failure', 'PX', outcome_record_ttl_ms, 'NX')
  if recorded then
    if include_ip then
      if redis.call('EXISTS', KEYS[1]) == 0 then
        redis.call('SET', KEYS[1], 1, 'PX', ip_window_ms)
      else
        redis.call('INCR', KEYS[1])
      end
    end

    if account_scoped then
      if redis.call('EXISTS', KEYS[2]) == 0 then
        redis.call('SET', KEYS[2], 1, 'PX', account_ip_window_ms)
      else
        redis.call('INCR', KEYS[2])
      end
      -- Always keep the per-factor counter. TOTP and Recovery Codes are
      -- distinct here even though their shared MFA account counter is common.
      if redis.call('EXISTS', KEYS[3]) == 0 then
        redis.call('SET', KEYS[3], 1, 'PX', account_global_window_ms)
      else
        redis.call('INCR', KEYS[3])
      end

      local global_failures_key = KEYS[3]
      local global_block_key = KEYS[7]
      if shared_mfa then
        if redis.call('EXISTS', KEYS[8]) == 0 then
          redis.call('SET', KEYS[8], 1, 'PX', account_global_window_ms)
        else
          redis.call('INCR', KEYS[8])
        end
        global_failures_key = KEYS[8]
        global_block_key = KEYS[10]
      end

      local global_failures = tonumber(redis.call('GET', global_failures_key) or '0')
      if shared_mfa and global_failures >= account_global_limit then
        -- NX prevents incoming traffic from extending an existing cooldown.
        redis.call('SET', global_block_key, '1', 'PX', account_global_block_ms, 'NX')
      end
    end
  end
elseif outcome == 'success' then
  local recorded = redis.call('SET', KEYS[11], 'success', 'PX', outcome_record_ttl_ms, 'NX')
  if recorded and account_scoped then
    redis.call('DEL', KEYS[2], KEYS[3], KEYS[7])
    if shared_mfa then redis.call('DEL', KEYS[8], KEYS[10]) end
  end
elseif outcome ~= 'neutral' then
  return redis.error_reply('invalid staff login attempt outcome')
end
return 1
`)

var recordSuccessfulStaffLoginScript = redis.NewScript(`
-- Preserve the IP-wide bucket, but clear account/IP and every independent
-- password/MFA factor counter after a complete authentication.
redis.call('DEL', KEYS[1], KEYS[2], KEYS[3], KEYS[4], KEYS[5], KEYS[6], KEYS[7])
return 1
`)

type RedisStaffLoginLimiter struct{ client redis.UniversalClient }

func NewRedisStaffLoginLimiter(client redis.UniversalClient) *RedisStaffLoginLimiter {
	return &RedisStaffLoginLimiter{client: client}
}

func (l *RedisStaffLoginLimiter) Ping(ctx context.Context) error {
	if l == nil || l.client == nil {
		return errors.New("Redis login limiter client is not configured")
	}
	return l.client.Ping(ctx).Err()
}

func (l *RedisStaffLoginLimiter) RecordSuccessfulLogin(
	ctx context.Context, clientIP, email string,
) error {
	if l == nil || l.client == nil {
		return errors.New("Redis login limiter client is not configured")
	}
	passwordKeys := redisLoginKeysForFactor(clientIP, email, staffLoginFactorPassword)
	totpKeys := redisLoginKeysForFactor(clientIP, email, staffLoginFactorTOTP)
	recoveryKeys := redisLoginKeysForFactor(clientIP, email, staffLoginFactorRecovery)
	clearKeys := []string{
		passwordKeys[1], passwordKeys[2], passwordKeys[6],
		totpKeys[2], recoveryKeys[2], totpKeys[7], totpKeys[9],
	}
	if err := recordSuccessfulStaffLoginScript.Run(ctx, l.client, clearKeys).Err(); err != nil {
		return fmt.Errorf("reset account login failures after successful MFA: %w", err)
	}
	return nil
}

func (l *RedisStaffLoginLimiter) Begin(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.BeginPasswordAuthentication(ctx, clientIP, email)
}

// BeginAuthentication is retained as a compatibility alias for password verification.
func (l *RedisStaffLoginLimiter) BeginAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.BeginPasswordAuthentication(ctx, clientIP, email)
}

func (l *RedisStaffLoginLimiter) BeginPasswordAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.begin(ctx, clientIP, email, staffLoginFactorPassword, true)
}

// BeginMFAAuthentication is retained as a TOTP-compatible alias. New callers
// should select the TOTP or Recovery Code method explicitly.
func (l *RedisStaffLoginLimiter) BeginMFAAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.BeginTOTPAuthentication(ctx, clientIP, email)
}

func (l *RedisStaffLoginLimiter) BeginTOTPAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.begin(ctx, clientIP, email, staffLoginFactorTOTP, true)
}

func (l *RedisStaffLoginLimiter) BeginRecoveryCodeAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.begin(ctx, clientIP, email, staffLoginFactorRecovery, true)
}

func (l *RedisStaffLoginLimiter) BeginMFAIPOnly(
	ctx context.Context, clientIP string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.BeginTOTPAuthentication(ctx, clientIP, "")
}

func (l *RedisStaffLoginLimiter) BeginMFAAccountAuthentication(
	ctx context.Context, clientIP, email string, recoveryCode bool,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	factor := staffLoginFactorTOTP
	if recoveryCode {
		factor = staffLoginFactorRecovery
	}
	return l.begin(ctx, clientIP, email, factor, false)
}

func (l *RedisStaffLoginLimiter) begin(
	ctx context.Context,
	clientIP, email string,
	factor staffLoginAuthenticationFactor,
	includeIP bool,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	if l == nil || l.client == nil {
		return nil, 0, false, errors.New("Redis login limiter client is not configured")
	}
	var randomID [18]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		return nil, 0, false, fmt.Errorf("generate login attempt identifier: %w", err)
	}
	attemptID := base64.RawURLEncoding.EncodeToString(randomID[:])
	keys := redisLoginKeysForFactor(clientIP, email, factor)
	accountScoped := factor == staffLoginFactorPassword || staffLoginHasAccountIdentity(email)
	sharedMFA := factor == staffLoginFactorTOTP || factor == staffLoginFactorRecovery
	accountGlobalConcurrency := staffLoginGlobalAccountConcurrency
	accountScopedValue := 0
	if accountScoped {
		accountScopedValue = 1
	}
	sharedMFAValue := 0
	if sharedMFA {
		sharedMFAValue = 1
	}
	includeIPValue := 0
	if includeIP {
		includeIPValue = 1
	}

	raw, err := beginStaffLoginScript.Run(ctx, l.client, keys,
		attemptID,
		staffLoginIPFailureLimit, staffLoginIPWindow.Milliseconds(),
		staffLoginAccountFailureLimit, staffLoginAccountWindow.Milliseconds(),
		staffLoginGlobalFailureLimit,
		staffLoginIPConcurrencyLimit, staffLoginAccountConcurrency,
		accountGlobalConcurrency,
		staffLoginInFlightTTL.Milliseconds(),
		staffLoginGlobalAccountBlockDuration.Milliseconds(),
		staffLoginGlobalDelayAfterFive.Milliseconds(),
		staffLoginGlobalDelayAfterTen.Milliseconds(),
		staffLoginGlobalDelayAfterFifteen.Milliseconds(),
		accountScopedValue,
		sharedMFAValue,
		includeIPValue,
	).Result()
	if err != nil {
		return nil, 0, false, fmt.Errorf("reserve login attempt in Redis: %w", err)
	}
	values, ok := raw.([]interface{})
	if !ok || len(values) != 3 {
		return nil, 0, false, errors.New("Redis login limiter returned malformed reservation result")
	}
	allowedValue, okAllowed := values[0].(int64)
	waitMS, okWait := values[1].(int64)
	delayMS, okDelay := values[2].(int64)
	if !okAllowed || !okWait || !okDelay ||
		(allowedValue != 0 && allowedValue != 1) || waitMS < 0 || delayMS < 0 {
		return nil, 0, false, errors.New("Redis login limiter returned invalid reservation values")
	}
	if allowedValue == 0 {
		wait := time.Duration(waitMS) * time.Millisecond
		if wait <= 0 {
			wait = time.Second
		}
		return nil, wait, false, nil
	}

	// The outcome key is unique per reservation and contains no account data.
	outcomeKey := keys[2] + ":result:" + attemptID
	finishKeys := append(append([]string(nil), keys...), outcomeKey)
	var once sync.Once
	var finishErr error
	finish := func(outcome StaffLoginAttemptOutcome) error {
		once.Do(func() {
			outcomeName := "neutral"
			switch outcome {
			case LoginOutcomeFailure:
				outcomeName = "failure"
			case LoginOutcomeSuccess:
				outcomeName = "success"
			case LoginOutcomeNeutral:
			default:
				finishErr = errors.New("invalid staff login attempt outcome")
				return
			}
			finishCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, finishErr = finishStaffLoginScript.Run(finishCtx, l.client, finishKeys,
				attemptID, outcomeName,
				staffLoginIPWindow.Milliseconds(),
				staffLoginAccountWindow.Milliseconds(),
				staffLoginGlobalAccountWindow.Milliseconds(),
				staffLoginGlobalFailureLimit,
				staffLoginGlobalAccountBlockDuration.Milliseconds(),
				staffLoginOutcomeRecordTTL.Milliseconds(),
				accountScopedValue,
				sharedMFAValue,
				includeIPValue,
			).Result()
			if finishErr != nil {
				finishErr = fmt.Errorf("finish login attempt in Redis: %w", finishErr)
			}
		})
		return finishErr
	}
	return finish, time.Duration(delayMS) * time.Millisecond, true, nil
}

func redisLoginKeys(clientIP, email string) []string {
	return redisLoginKeysForFactor(clientIP, email, staffLoginFactorPassword)
}

func redisLoginKeysForFactor(
	clientIP, email string, factor staffLoginAuthenticationFactor,
) []string {
	factorKeys := loginRateKeysForFactor(clientIP, email, factor)
	totpKeys := loginRateKeysForFactor(clientIP, email, staffLoginFactorTOTP)
	ipBase := "staff-login:v2:" + factorKeys[0].value
	accountIPBase := "staff-login:v2:" + factorKeys[1].value
	factorBase := "staff-login:v2:" + factorKeys[2].value
	mfaGlobalBase := "staff-login:v2:" + totpKeys[len(totpKeys)-1].value
	return []string{
		ipBase + ":failures",
		accountIPBase + ":failures",
		factorBase + ":failures",
		ipBase + ":inflight",
		accountIPBase + ":inflight",
		factorBase + ":inflight",
		factorBase + ":blocked",
		mfaGlobalBase + ":failures",
		mfaGlobalBase + ":inflight",
		mfaGlobalBase + ":blocked",
	}
}
