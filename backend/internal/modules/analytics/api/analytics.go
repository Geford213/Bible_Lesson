package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/domain"
)

var ErrInvalidLimit = domain.ErrInvalidLimit

// Analytics exposes only the asynchronous event-ingestion use case. It does
// not participate in business commands or their PostgreSQL transactions.
type Analytics interface {
	ProcessPendingEvents(context.Context, int) (int, error)
}

type analytics struct {
	processor *application.Processor
}

func NewAnalytics(processor *application.Processor) Analytics {
	if processor == nil {
		return nil
	}
	return &analytics{processor: processor}
}

func (a *analytics) ProcessPendingEvents(ctx context.Context, limit int) (int, error) {
	if a == nil || a.processor == nil {
		return 0, domain.ErrInvalidEvent
	}
	return a.processor.ProcessPending(ctx, limit)
}

var _ Analytics = (*analytics)(nil)
