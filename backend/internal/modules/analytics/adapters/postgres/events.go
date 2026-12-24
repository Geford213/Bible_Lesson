package postgres

import (
	"context"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const pendingEventsQuery = `
	SELECT id, event_type, aggregate_type, aggregate_id, payload, occurred_at
	FROM public.integration_events_outbox
	WHERE processed_at IS NULL
	ORDER BY id
	LIMIT $1
	FOR UPDATE SKIP LOCKED
`

type EventStore struct {
	pool *pgxpool.Pool
}

func NewEventStore(pool *pgxpool.Pool) *EventStore {
	if pool == nil {
		return nil
	}
	return &EventStore{pool: pool}
}

func (s *EventStore) ConsumePending(ctx context.Context, limit int) (int, error) {
	if s == nil || s.pool == nil || limit < 1 || limit > 500 {
		return 0, domain.ErrInvalidLimit
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, fmt.Errorf("begin Analytics outbox batch: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, pendingEventsQuery, limit)
	if err != nil {
		return 0, fmt.Errorf("lock pending Analytics outbox events: %w", err)
	}
	events := make([]domain.Event, 0, limit)
	for rows.Next() {
		var event domain.Event
		var eventType string
		if err := rows.Scan(
			&event.SourceID, &eventType, &event.AggregateType, &event.AggregateID,
			&event.Payload, &event.OccurredAt,
		); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan Analytics outbox event: %w", err)
		}
		event.Type = domain.EventType(eventType)
		if err := event.Validate(); err != nil {
			rows.Close()
			return 0, fmt.Errorf("validate Analytics outbox event %d: %w", event.SourceID, err)
		}
		events = append(events, event)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return 0, fmt.Errorf("iterate Analytics outbox events: %w", rowsErr)
	}

	for _, event := range events {
		if _, err := tx.Exec(ctx, `
			INSERT INTO public.analytics_events (
				source_event_id, event_type, aggregate_type, aggregate_id, payload, occurred_at
			)
			VALUES ($1, $2, $3, $4, $5::jsonb, $6)
			ON CONFLICT (source_event_id) DO NOTHING
		`, event.SourceID, string(event.Type), event.AggregateType,
			event.AggregateID, []byte(event.Payload), event.OccurredAt); err != nil {
			return 0, fmt.Errorf("persist Analytics event %d: %w", event.SourceID, err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE public.integration_events_outbox
			SET processed_at = clock_timestamp()
			WHERE id = $1 AND processed_at IS NULL
		`, event.SourceID); err != nil {
			return 0, fmt.Errorf("acknowledge Analytics event %d: %w", event.SourceID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit Analytics outbox batch: %w", err)
	}
	return len(events), nil
}

var _ ports.EventStore = (*EventStore)(nil)
