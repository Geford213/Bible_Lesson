package eventing

import (
	"context"
	"fmt"
)

// Producer writes Integration Events through an Appender. The Appender is
// required to join the transaction carried in ctx; publishing outside a
// TransactionRunner callback is rejected by the PostgreSQL adapter.
type Producer struct {
	appender Appender
	registry *Registry
}

func NewProducer(appender Appender, registry *Registry) (*Producer, error) {
	if appender == nil || registry == nil {
		return nil, fmt.Errorf("%w: producer requires an appender and registry", ErrInvalidConfiguration)
	}
	return &Producer{appender: appender, registry: registry}, nil
}

// Publish atomically stores the envelope and the exact set of matching
// consumer targets. The returned envelope contains the database-assigned
// aggregate sequence number.
func (p *Producer) Publish(ctx context.Context, envelope Envelope) (Envelope, error) {
	if ctx == nil {
		return Envelope{}, ErrNilContext
	}
	if p == nil || p.appender == nil || p.registry == nil {
		return Envelope{}, fmt.Errorf("%w: producer is not configured", ErrInvalidConfiguration)
	}
	if err := envelope.Validate(); err != nil {
		return Envelope{}, err
	}
	if envelope.Metadata == nil {
		envelope.Metadata = map[string]string{}
	}
	consumers := p.registry.ConsumersFor(envelope)
	if len(consumers) == 0 {
		return Envelope{}, ErrNoConsumers
	}
	return p.appender.Append(ctx, envelope, consumers)
}
