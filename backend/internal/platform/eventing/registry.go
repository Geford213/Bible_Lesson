package eventing

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Registry stores the consumers available in this process. A producer takes a
// sorted snapshot of matching consumer names when it writes the outbox event;
// later registrations do not silently receive historical events.
type Registry struct {
	mu        sync.RWMutex
	consumers map[string]Consumer
}

func NewRegistry() *Registry {
	return &Registry{consumers: make(map[string]Consumer)}
}

// Register adds a consumer with explicit event type/version support. Duplicate
// names and overlapping version ranges are rejected instead of being replaced.
func (r *Registry) Register(consumer Consumer) error {
	if r == nil {
		return fmt.Errorf("%w: registry is nil", ErrInvalidConfiguration)
	}
	consumer.Name = strings.TrimSpace(consumer.Name)
	if !namePattern.MatchString(consumer.Name) {
		return fmt.Errorf("%w: consumer name must be a lowercase identifier", ErrInvalidConfiguration)
	}
	if consumer.Handler == nil {
		return fmt.Errorf("%w: consumer %q has no handler", ErrInvalidConfiguration, consumer.Name)
	}
	if len(consumer.Subscriptions) == 0 {
		return fmt.Errorf("%w: consumer %q has no subscriptions", ErrInvalidConfiguration, consumer.Name)
	}
	subscriptions := append([]Subscription(nil), consumer.Subscriptions...)
	for i, subscription := range subscriptions {
		if !eventTypePattern.MatchString(subscription.EventType) ||
			subscription.MinVersion <= 0 ||
			subscription.MaxVersion < subscription.MinVersion {
			return fmt.Errorf("%w: invalid subscription for consumer %q", ErrInvalidConfiguration, consumer.Name)
		}
		for j := 0; j < i; j++ {
			other := subscriptions[j]
			if other.EventType == subscription.EventType &&
				subscription.MinVersion <= other.MaxVersion &&
				other.MinVersion <= subscription.MaxVersion {
				return fmt.Errorf("%w: overlapping version ranges for %s", ErrInvalidConfiguration, subscription.EventType)
			}
		}
	}
	consumer.Subscriptions = subscriptions

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.consumers == nil {
		r.consumers = make(map[string]Consumer)
	}
	if _, exists := r.consumers[consumer.Name]; exists {
		return fmt.Errorf("%w: consumer %q is already registered", ErrInvalidConfiguration, consumer.Name)
	}
	r.consumers[consumer.Name] = consumer
	return nil
}

// Has reports whether a named consumer is registered.
func (r *Registry) Has(name string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.consumers[name]
	return ok
}

// ConsumersFor returns the names of all consumers that explicitly support the
// event version. The returned list is stable and independent of map ordering.
func (r *Registry) ConsumersFor(envelope Envelope) []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.consumers))
	for name, consumer := range r.consumers {
		if supports(consumer, envelope.EventType, envelope.EventVersion) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// Resolve returns the handler only when the consumer explicitly supports this
// event type and version. Unknown versions fail closed.
func (r *Registry) Resolve(name string, envelope Envelope) (Handler, error) {
	if r == nil {
		return nil, ErrUnknownConsumer
	}
	r.mu.RLock()
	consumer, ok := r.consumers[name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownConsumer, name)
	}
	if !supports(consumer, envelope.EventType, envelope.EventVersion) {
		return nil, &UnsupportedEventVersionError{
			Consumer: name, EventType: envelope.EventType, Version: envelope.EventVersion,
		}
	}
	return consumer.Handler, nil
}

func supports(consumer Consumer, eventType string, version int) bool {
	for _, subscription := range consumer.Subscriptions {
		if subscription.EventType == eventType &&
			version >= subscription.MinVersion &&
			version <= subscription.MaxVersion {
			return true
		}
	}
	return false
}
