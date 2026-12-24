package application

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/ports"
)

const MaxBatchSize = 500

type Processor struct {
	store ports.EventStore
}

func NewProcessor(store ports.EventStore) *Processor {
	return &Processor{store: store}
}

func (p *Processor) ProcessPending(ctx context.Context, limit int) (int, error) {
	if p == nil || p.store == nil {
		return 0, domain.ErrInvalidEvent
	}
	if limit < 1 || limit > MaxBatchSize {
		return 0, domain.ErrInvalidLimit
	}
	return p.store.ConsumePending(ctx, limit)
}
