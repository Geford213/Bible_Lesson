package eventing

import (
	"context"
	"fmt"
	"time"
)

// DispatcherOptions controls the durable fan-out pass from outbox targets to
// independent consumer delivery rows.
type DispatcherOptions struct {
	BatchSize    int
	PollInterval time.Duration
}

// Dispatcher is a restart-safe worker. Dispatch is idempotent, so multiple
// dispatcher processes may run concurrently.
type Dispatcher struct {
	store   DispatcherStore
	options DispatcherOptions
}

func NewDispatcher(store DispatcherStore, options DispatcherOptions) (*Dispatcher, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: dispatcher store is nil", ErrInvalidConfiguration)
	}
	if options.BatchSize <= 0 {
		options.BatchSize = 100
	}
	if options.PollInterval <= 0 {
		options.PollInterval = time.Second
	}
	return &Dispatcher{store: store, options: options}, nil
}

// RunOnce materializes at most one batch of per-consumer deliveries.
func (d *Dispatcher) RunOnce(ctx context.Context) (int64, error) {
	if ctx == nil {
		return 0, ErrNilContext
	}
	if d == nil || d.store == nil {
		return 0, fmt.Errorf("%w: dispatcher is not configured", ErrInvalidConfiguration)
	}
	return d.store.Dispatch(ctx, d.options.BatchSize)
}

// Run polls until ctx is canceled. Cancellation is a graceful shutdown signal.
func (d *Dispatcher) Run(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		count, err := d.RunOnce(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if count >= int64(d.options.BatchSize) {
			continue
		}
		timer := time.NewTimer(d.options.PollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}
