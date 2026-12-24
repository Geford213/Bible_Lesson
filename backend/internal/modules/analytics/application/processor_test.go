package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/domain"
)

type eventStoreFake struct {
	count int
	err   error
	limit int
	calls int
}

func (f *eventStoreFake) ConsumePending(_ context.Context, limit int) (int, error) {
	f.calls++
	f.limit = limit
	return f.count, f.err
}

func TestProcessPendingValidatesBatchAndDelegates(t *testing.T) {
	store := &eventStoreFake{count: 12}
	processor := NewProcessor(store)
	count, err := processor.ProcessPending(context.Background(), 100)
	if err != nil || count != 12 || store.calls != 1 || store.limit != 100 {
		t.Fatalf("result=%d calls=%d limit=%d err=%v", count, store.calls, store.limit, err)
	}
	if _, err := processor.ProcessPending(context.Background(), 0); !errors.Is(err, domain.ErrInvalidLimit) {
		t.Fatalf("zero limit error = %v", err)
	}
	if _, err := processor.ProcessPending(context.Background(), MaxBatchSize+1); !errors.Is(err, domain.ErrInvalidLimit) {
		t.Fatalf("oversized limit error = %v", err)
	}
	if store.calls != 1 {
		t.Fatalf("invalid batches reached the store %d times", store.calls-1)
	}
}

func TestProcessPendingReturnsStoreError(t *testing.T) {
	want := errors.New("database unavailable")
	processor := NewProcessor(&eventStoreFake{err: want})
	if _, err := processor.ProcessPending(context.Background(), 1); !errors.Is(err, want) {
		t.Fatalf("store error = %v, want %v", err, want)
	}
}

func TestEventValidationRejectsUnknownAndMalformedEvents(t *testing.T) {
	valid := domain.Event{
		SourceID: 1, Type: domain.IdentityStudentRegistered,
		AggregateType: "student", AggregateID: 8,
		Payload:    []byte(`{"student_id":8}`),
		OccurredAt: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC),
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid event rejected: %v", err)
	}
	valid.Type = "custom.unknown"
	if !errors.Is(valid.Validate(), domain.ErrInvalidEvent) {
		t.Fatal("unknown event type must be rejected")
	}
}
