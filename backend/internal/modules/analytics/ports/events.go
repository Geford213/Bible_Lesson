package ports

import "context"

// EventStore atomically moves a bounded batch from the integration outbox to
// the Analytics inbox. Implementations must be safe for concurrent workers.
type EventStore interface {
	ConsumePending(context.Context, int) (int, error)
}
