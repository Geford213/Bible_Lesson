package service

import "context"

// SendGate bounds concurrent Telegram sends across all delivery workers.
type SendGate struct {
	semaphore chan struct{}
}

func NewSendGate(maxConcurrent int) *SendGate {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	}
	return &SendGate{semaphore: make(chan struct{}, maxConcurrent)}
}

func (g *SendGate) Do(ctx context.Context, send func() error) error {
	if send == nil {
		return nil
	}
	if g == nil || g.semaphore == nil {
		return send()
	}
	select {
	case g.semaphore <- struct{}{}:
		defer func() { <-g.semaphore }()
		return send()
	case <-ctx.Done():
		return ctx.Err()
	}
}
