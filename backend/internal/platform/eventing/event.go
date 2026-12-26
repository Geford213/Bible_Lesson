package eventing

import (
	"context"
	"time"
)

// Handler performs only database work that participates in the supplied
// transaction. External HTTP, Telegram, email, and other side effects must be
// represented by another durable outbox operation, never executed here.
type Handler func(context.Context, Envelope) error

// Subscription declares the event versions a consumer can process. Inclusive
// bounds allow a consumer to accept compatible versions during rolling
// upgrades without silently interpreting unknown payloads.
type Subscription struct {
	EventType   string
	MinVersion  int
	MaxVersion  int
}

// Consumer is a named event handler with explicit schema compatibility.
type Consumer struct {
	Name          string
	Handler       Handler
	Subscriptions []Subscription
}

// Appender persists an event and its consumer targets in the caller's active
// PostgreSQL transaction. Implementations must not start or commit a transaction.
type Appender interface {
	Append(context.Context, Envelope, []string) (Envelope, error)
}

// DispatcherStore materializes durable per-consumer deliveries from the
// consumer-target snapshot written with each outbox event.
type DispatcherStore interface {
	Dispatch(context.Context, int) (int64, error)
}

// Delivery is one consumer's independently leased attempt to process an event.
type Delivery struct {
	Event        Envelope
	ConsumerName string
	WorkerID     string
	LeaseToken   string
	LeaseUntil   time.Time
	Attempt      int
}

// DeliveryStore is the persistence boundary used by a consumer worker.
// Process must atomically commit the Inbox acknowledgement and handler database
// changes. Fail records retry/dead-letter state independently for this consumer.
type DeliveryStore interface {
	Claim(context.Context, string, string, int, time.Duration, int) ([]Delivery, error)
	RenewLease(context.Context, Delivery, time.Duration) (bool, error)
	Process(context.Context, Delivery, Handler) error
	Fail(context.Context, Delivery, error, bool, RetryPolicy) error
	Replay(context.Context, string, string) error
}
