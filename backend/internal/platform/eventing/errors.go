package eventing

import (
	"errors"
	"fmt"
)

var (
	ErrNilContext              = errors.New("eventing: context is nil")
	ErrInvalidEnvelope         = errors.New("eventing: invalid event envelope")
	ErrNoActiveTransaction     = errors.New("eventing: publishing requires an active PostgreSQL transaction")
	ErrNoConsumers             = errors.New("eventing: event has no registered consumers")
	ErrUnknownConsumer         = errors.New("eventing: unknown consumer")
	ErrUnsupportedEventVersion = errors.New("eventing: unsupported event version")
	ErrLeaseLost               = errors.New("eventing: delivery lease was lost or expired")
	ErrInvalidLease            = errors.New("eventing: invalid delivery lease")
	ErrNoReplayableDelivery    = errors.New("eventing: delivery is not dead-lettered and cannot be replayed")
	ErrInvalidConfiguration    = errors.New("eventing: invalid configuration")
)

// UnsupportedEventVersionError identifies a consumer that has no handler
// compatible with the event's type and version. Such deliveries are permanent
// failures until the consumer is upgraded or the event is explicitly replayed.
type UnsupportedEventVersionError struct {
	Consumer  string
	EventType string
	Version   int
}

func (e *UnsupportedEventVersionError) Error() string {
	return fmt.Sprintf("%v: consumer %q does not support %s v%d", ErrUnsupportedEventVersion, e.Consumer, e.EventType, e.Version)
}

func (e *UnsupportedEventVersionError) Unwrap() error   { return ErrUnsupportedEventVersion }
func (e *UnsupportedEventVersionError) Permanent() bool { return true }

// PermanentError marks a failure that must be dead-lettered without retrying.
type PermanentError struct {
	Err error
}

func (e *PermanentError) Error() string {
	if e == nil || e.Err == nil {
		return "eventing: permanent consumer failure"
	}
	return e.Err.Error()
}

func (e *PermanentError) Unwrap() error   { return e.Err }
func (e *PermanentError) Permanent() bool { return true }

// PanicError reports a recovered panic from a consumer. The worker recovers
// panics so one faulty handler cannot terminate the process or other consumers.
type PanicError struct {
	Value string
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("eventing: consumer panicked: %s", e.Value)
}

// MarkPermanent marks err as non-retryable. A nil error remains nil.
func MarkPermanent(err error) error {
	if err == nil {
		return nil
	}
	return &PermanentError{Err: err}
}

// IsPermanent reports whether err, or one of its wrapped causes, is permanent.
func IsPermanent(err error) bool {
	var permanent interface{ Permanent() bool }
	return errors.As(err, &permanent) && permanent.Permanent()
}

// IsRetryableStoreError reports whether a storage adapter identified err as a
// transient infrastructure failure. Long-lived workers may retry these errors;
// configuration, validation, and consumer failures remain visible to callers.
func IsRetryableStoreError(err error) bool {
	var retryable interface{ Retryable() bool }
	return errors.As(err, &retryable) && retryable.Retryable()
}
