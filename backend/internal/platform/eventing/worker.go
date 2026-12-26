package eventing

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// WorkerOptions configures one consumer's execution loop. Multiple workers may
// use the same consumer name; PostgreSQL leases and Inbox uniqueness coordinate
// them without imposing a global event order.
type WorkerOptions struct {
	ConsumerName  string
	WorkerID      string
	BatchSize     int
	PollInterval  time.Duration
	LeaseDuration time.Duration
	Retry         RetryPolicy
}

// Worker executes deliveries for exactly one consumer. A failure is persisted
// against that consumer only; it cannot change another consumer's delivery.
type Worker struct {
	store    DeliveryStore
	registry *Registry
	options  WorkerOptions
}

func NewWorker(store DeliveryStore, registry *Registry, options WorkerOptions) (*Worker, error) {
	if store == nil || registry == nil {
		return nil, fmt.Errorf("%w: worker requires a delivery store and registry", ErrInvalidConfiguration)
	}
	if options.ConsumerName == "" || !registry.Has(options.ConsumerName) {
		return nil, fmt.Errorf("%w: consumer %q is not registered", ErrUnknownConsumer, options.ConsumerName)
	}
	if options.WorkerID == "" {
		workerID, err := newUUID()
		if err != nil {
			return nil, err
		}
		options.WorkerID = workerID
	}
	if options.BatchSize <= 0 {
		options.BatchSize = 10
	}
	if options.PollInterval <= 0 {
		options.PollInterval = time.Second
	}
	if options.LeaseDuration <= 0 {
		options.LeaseDuration = 30 * time.Second
	}
	options.Retry = options.Retry.Normalize()
	return &Worker{store: store, registry: registry, options: options}, nil
}

// RunOnce claims and processes one batch. It is exposed for deterministic
// scheduling and tests; a successful return means all failures in the batch
// were durably recorded or the lease was safely lost.
func (w *Worker) RunOnce(ctx context.Context) (int, error) {
	if ctx == nil {
		return 0, ErrNilContext
	}
	if ctx.Err() != nil {
		return 0, nil
	}
	if w == nil || w.store == nil {
		return 0, fmt.Errorf("%w: worker is not configured", ErrInvalidConfiguration)
	}
	deliveries, err := w.store.Claim(
		ctx,
		w.options.ConsumerName,
		w.options.WorkerID,
		w.options.BatchSize,
		w.options.LeaseDuration,
		w.options.Retry.MaxAttempts,
	)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil
		}
		return 0, err
	}
	processed := 0
	for _, delivery := range deliveries {
		if ctx.Err() != nil {
			break
		}
		if err := w.process(ctx, delivery); err != nil {
			return processed, err
		}
		processed++
	}
	return processed, nil
}

// Run continuously claims work until cancellation. In-flight handlers receive
// the canceled context; the worker records a bounded failure update when it
// can, and unacknowledged leases are recoverable after expiration.
func (w *Worker) Run(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	for ctx.Err() == nil {
		count, err := w.RunOnce(ctx)
		if err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		timer := time.NewTimer(w.options.PollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
	return nil
}

func (w *Worker) process(ctx context.Context, delivery Delivery) error {
	handler, err := w.registry.Resolve(w.options.ConsumerName, delivery.Event)
	if err != nil {
		return w.recordFailure(ctx, delivery, err, IsPermanent(err))
	}

	workCtx, cancel := context.WithCancel(ctx)
	renewErr := make(chan error, 1)
	renewDone := make(chan struct{})
	interval := w.options.LeaseDuration / 3
	if interval <= 0 {
		interval = time.Millisecond
	}
	go func() {
		defer close(renewDone)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-workCtx.Done():
				return
			case <-ticker.C:
				ok, renewFailure := w.store.RenewLease(workCtx, delivery, w.options.LeaseDuration)
				if renewFailure != nil {
					select {
					case renewErr <- renewFailure:
					default:
					}
					cancel()
					return
				}
				if !ok {
					select {
					case renewErr <- ErrLeaseLost:
					default:
					}
					cancel()
					return
				}
			}
		}
	}()

	processErr := w.store.Process(workCtx, delivery, recoverPanics(handler))
	cancel()
	<-renewDone

	select {
	case failure := <-renewErr:
		if errors.Is(failure, ErrLeaseLost) {
			return nil
		}
		return failure
	default:
	}
	if errors.Is(processErr, ErrLeaseLost) {
		return nil
	}
	if processErr == nil {
		return nil
	}
	return w.recordFailure(ctx, delivery, processErr, IsPermanent(processErr))
}

func (w *Worker) recordFailure(ctx context.Context, delivery Delivery, cause error, permanent bool) error {
	if cause == nil {
		return nil
	}
	failureCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := w.store.Fail(failureCtx, delivery, cause, permanent, w.options.Retry)
	if errors.Is(err, ErrLeaseLost) {
		return nil
	}
	return err
}

func recoverPanics(handler Handler) Handler {
	return func(ctx context.Context, envelope Envelope) (err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				err = &PanicError{Value: fmt.Sprint(recovered)}
			}
		}()
		return handler(ctx, envelope)
	}
}
