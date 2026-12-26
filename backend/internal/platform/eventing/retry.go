package eventing

import (
	"context"
	"time"
)

const (
	defaultMaxAttempts    = 8
	defaultInitialBackoff = time.Second
	defaultMaximumBackoff = 5 * time.Minute
)

// RetryPolicy defines a finite exponential retry schedule. Attempt counts start
// at one when a delivery is first leased. Delay is deterministic so it can be
// tested and inspected; consumers should remain idempotent regardless.
type RetryPolicy struct {
	MaxAttempts  int
	InitialDelay time.Duration
	MaximumDelay time.Duration
}

// DefaultRetryPolicy returns the platform default finite retry policy.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxAttempts:  defaultMaxAttempts,
		InitialDelay: defaultInitialBackoff,
		MaximumDelay: defaultMaximumBackoff,
	}
}

// Normalize applies safe defaults and bounds invalid retry values.
func (p RetryPolicy) Normalize() RetryPolicy {
	defaults := DefaultRetryPolicy()
	if p.MaxAttempts <= 0 {
		p.MaxAttempts = defaults.MaxAttempts
	}
	if p.InitialDelay <= 0 {
		p.InitialDelay = defaults.InitialDelay
	}
	if p.MaximumDelay <= 0 {
		p.MaximumDelay = defaults.MaximumDelay
	}
	if p.MaximumDelay < p.InitialDelay {
		p.MaximumDelay = p.InitialDelay
	}
	return p
}

// Delay returns the capped exponential delay for a one-based attempt number.
func (p RetryPolicy) Delay(attempt int) time.Duration {
	p = p.Normalize()
	if attempt <= 1 {
		return p.InitialDelay
	}
	delay := p.InitialDelay
	for i := 1; i < attempt && delay < p.MaximumDelay; i++ {
		if delay > p.MaximumDelay/2 {
			return p.MaximumDelay
		}
		delay *= 2
	}
	if delay > p.MaximumDelay {
		return p.MaximumDelay
	}
	return delay
}


// waitForPollInterval waits between worker/dispatcher retries and stops promptly
// when the owning service context is canceled.
func waitForPollInterval(ctx context.Context, interval time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if interval <= 0 {
		return true
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
