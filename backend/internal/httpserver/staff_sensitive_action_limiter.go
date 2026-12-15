package httpserver

import (
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"time"
)

const (
	staffSensitiveActionGlobalBurst       = 30
	staffSensitiveActionGlobalRefill      = 2 * time.Second
	staffSensitiveActionLimiterMaxEntries = 16_384
	staffSensitiveActionLimiterIdleTTL    = 24 * time.Hour
	staffSensitiveActionCleanupInterval   = 5 * time.Minute
)

const (
	staffActionCredentialReset = "credential_reset"
	staffActionMFASecurity     = "mfa_security"
	staffActionAccessControl   = "access_control"
	staffActionAccountCreate   = "account_create"
	staffActionStudentAssign   = "student_assignment"
	staffActionSessionControl  = "session_control"
	staffActionTelegramLink    = "telegram_link"
	staffActionContentWrite    = "content_write"
	staffActionContentPublish  = "content_publish"
	staffActionContentReview   = "content_review"
	staffActionReferralLink    = "referral_link"
	staffActionStudentData     = "student_data"
)

type staffSensitiveActionPolicy struct {
	burst        int
	refillPeriod time.Duration
}

var staffSensitiveActionPolicies = map[string]staffSensitiveActionPolicy{
	// Three immediate resets, then one additional reset every five minutes.
	staffActionCredentialReset: {burst: 3, refillPeriod: 5 * time.Minute},
	// MFA device and recovery-code changes share one account-wide action bucket.
	staffActionMFASecurity:    {burst: 5, refillPeriod: 3 * time.Minute},
	staffActionAccessControl:  {burst: 10, refillPeriod: time.Minute},
	staffActionAccountCreate:  {burst: 5, refillPeriod: 2 * time.Minute},
	staffActionStudentAssign:  {burst: 10, refillPeriod: 30 * time.Second},
	staffActionSessionControl: {burst: 10, refillPeriod: time.Minute},
	staffActionTelegramLink:   {burst: 3, refillPeriod: 200 * time.Second},
	// Content editing and answer review can be repetitive during normal work.
	staffActionContentWrite:   {burst: 20, refillPeriod: 3 * time.Second},
	staffActionContentPublish: {burst: 5, refillPeriod: 2 * time.Minute},
	staffActionContentReview:  {burst: 20, refillPeriod: 3 * time.Second},
	staffActionReferralLink:   {burst: 3, refillPeriod: 200 * time.Second},
	staffActionStudentData:    {burst: 20, refillPeriod: 3 * time.Second},
}

// StaffSensitiveActionRateLimiter protects authenticated staff mutations.
// The action key is a server-defined category, never a client-provided value.
type StaffSensitiveActionRateLimiter interface {
	Allow(context.Context, int64, string) (time.Duration, bool, error)
	Ping(context.Context) error
}

type staffSensitiveActionBucket struct {
	tokens     float64
	lastRefill time.Time
	lastSeen   time.Time
}

// staffSensitiveActionLimiter is the bounded in-memory implementation used
// by unit tests and non-production constructors. Production uses Redis so
// limits are shared between every backend instance.
type staffSensitiveActionLimiter struct {
	mu          sync.Mutex
	now         func() time.Time
	buckets     map[string]staffSensitiveActionBucket
	lastCleanup time.Time
}

func newStaffSensitiveActionLimiter() *staffSensitiveActionLimiter {
	return newStaffSensitiveActionLimiterWithClock(time.Now)
}

func newStaffSensitiveActionLimiterWithClock(now func() time.Time) *staffSensitiveActionLimiter {
	if now == nil {
		now = time.Now
	}
	return &staffSensitiveActionLimiter{
		now:     now,
		buckets: make(map[string]staffSensitiveActionBucket),
	}
}

func (l *staffSensitiveActionLimiter) Ping(context.Context) error {
	if l == nil {
		return errors.New("staff sensitive action limiter is not configured")
	}
	return nil
}

func (l *staffSensitiveActionLimiter) Allow(
	ctx context.Context,
	staffID int64,
	action string,
) (time.Duration, bool, error) {
	if l == nil {
		return 0, false, errors.New("staff sensitive action limiter is not configured")
	}
	if ctx == nil {
		return 0, false, errors.New("staff sensitive action limiter requires a context")
	}
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	if staffID <= 0 {
		return 0, false, errors.New("staff sensitive action limiter requires a valid staff ID")
	}
	policy, exists := staffSensitiveActionPolicies[action]
	if !exists {
		return 0, false, errors.New("unknown staff sensitive action category")
	}

	now := l.now()
	globalPolicy := staffSensitiveActionPolicy{
		burst:        staffSensitiveActionGlobalBurst,
		refillPeriod: staffSensitiveActionGlobalRefill,
	}
	globalKey := strconv.FormatInt(staffID, 10) + ":global"
	actionKey := strconv.FormatInt(staffID, 10) + ":" + action

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.buckets == nil {
		l.buckets = make(map[string]staffSensitiveActionBucket)
	}
	if now.Sub(l.lastCleanup) >= staffSensitiveActionCleanupInterval ||
		len(l.buckets) >= staffSensitiveActionLimiterMaxEntries {
		l.cleanupExpiredLocked(now)
		l.lastCleanup = now
	}

	needed := 0
	if _, ok := l.buckets[globalKey]; !ok {
		needed++
	}
	if _, ok := l.buckets[actionKey]; !ok {
		needed++
	}
	if len(l.buckets)+needed > staffSensitiveActionLimiterMaxEntries {
		return time.Second, false, nil
	}

	globalBucket := l.refillLocked(globalKey, globalPolicy, now)
	actionBucket := l.refillLocked(actionKey, policy, now)

	globalWait := staffSensitiveActionRetryAfter(globalBucket.tokens, globalPolicy)
	actionWait := staffSensitiveActionRetryAfter(actionBucket.tokens, policy)
	globalBucket.lastSeen = now
	actionBucket.lastSeen = now
	if globalWait > 0 || actionWait > 0 {
		l.buckets[globalKey] = globalBucket
		l.buckets[actionKey] = actionBucket
		if actionWait > globalWait {
			globalWait = actionWait
		}
		return globalWait, false, nil
	}

	globalBucket.tokens--
	actionBucket.tokens--
	l.buckets[globalKey] = globalBucket
	l.buckets[actionKey] = actionBucket
	return 0, true, nil
}

func (l *staffSensitiveActionLimiter) refillLocked(
	key string,
	policy staffSensitiveActionPolicy,
	now time.Time,
) staffSensitiveActionBucket {
	bucket, exists := l.buckets[key]
	if !exists {
		return staffSensitiveActionBucket{
			tokens:     float64(policy.burst),
			lastRefill: now,
			lastSeen:   now,
		}
	}
	if elapsed := now.Sub(bucket.lastRefill); elapsed > 0 {
		bucket.tokens += float64(elapsed) / float64(policy.refillPeriod)
		if bucket.tokens > float64(policy.burst) {
			bucket.tokens = float64(policy.burst)
		}
		bucket.lastRefill = now
	}
	bucket.lastSeen = now
	return bucket
}

func staffSensitiveActionRetryAfter(tokens float64, policy staffSensitiveActionPolicy) time.Duration {
	if tokens >= 1 {
		return 0
	}
	missing := 1 - tokens
	wait := time.Duration(math.Ceil(missing * float64(policy.refillPeriod)))
	if wait < time.Second {
		wait = time.Second
	}
	return wait
}

func (l *staffSensitiveActionLimiter) cleanupExpiredLocked(now time.Time) {
	for key, bucket := range l.buckets {
		if now.Sub(bucket.lastSeen) >= staffSensitiveActionLimiterIdleTTL {
			delete(l.buckets, key)
		}
	}
}
