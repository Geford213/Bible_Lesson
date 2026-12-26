package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/platform/eventing"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestValidConsumerName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "analytics", want: true},
		{name: "notifications.telegram", want: true},
		{name: "course-worker_v2", want: true},
		{name: "", want: false},
		{name: "Uppercase", want: false},
		{name: " leading-space", want: false},
		{name: "trailing-space ", want: false},
		{name: "has/slash", want: false},
		{name: strings.Repeat("a", 65), want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validConsumerName(test.name); got != test.want {
				t.Fatalf("validConsumerName(%q) = %v, want %v", test.name, got, test.want)
			}
		})
	}
}

func TestValidWorkerID(t *testing.T) {
	for _, test := range []struct {
		value string
		want  bool
	}{
		{value: "worker-1", want: true},
		{value: "worker:pod_2", want: true},
		{value: "", want: false},
		{value: " worker-1", want: false},
		{value: "worker-1 ", want: false},
		{value: strings.Repeat("w", 129), want: false},
		{value: "worker\x00id", want: false},
	} {
		if got := validWorkerID(test.value); got != test.want {
			t.Errorf("validWorkerID(%q) = %v, want %v", test.value, got, test.want)
		}
	}
}

func TestValidateLeaseDelivery(t *testing.T) {
	envelope, err := eventing.NewEnvelope(
		"learning.lesson_completed", 1, "learning", "student", "student-17",
		map[string]any{"student_id": 17},
	)
	if err != nil {
		t.Fatal(err)
	}
	envelope.SequenceNumber = 1
	valid := eventing.Delivery{
		Event: envelope, ConsumerName: "learning-worker", WorkerID: "worker-1",
		LeaseToken: "550e8400-e29b-41d4-a716-446655440000",
	}
	if err := validateLeaseDelivery(valid); err != nil {
		t.Fatalf("valid lease rejected: %v", err)
	}

	tests := []struct {
		name     string
		delivery eventing.Delivery
		want     error
	}{
		{
			name: "missing worker",
			delivery: func() eventing.Delivery {
				d := valid
				d.WorkerID = ""
				return d
			}(),
			want: eventing.ErrInvalidLease,
		},
		{
			name: "invalid lease token",
			delivery: func() eventing.Delivery {
				d := valid
				d.LeaseToken = "not-a-uuid"
				return d
			}(),
			want: eventing.ErrInvalidLease,
		},
		{
			name: "invalid consumer",
			delivery: func() eventing.Delivery {
				d := valid
				d.ConsumerName = "Bad Consumer"
				return d
			}(),
			want: eventing.ErrInvalidLease,
		},
		{
			name: "missing aggregate sequence",
			delivery: func() eventing.Delivery {
				d := valid
				d.Event.SequenceNumber = 0
				return d
			}(),
			want: eventing.ErrInvalidEnvelope,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateLeaseDelivery(test.delivery); !errors.Is(err, test.want) {
				t.Fatalf("validateLeaseDelivery() error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestAppendRejectsNilStoreBeforeTransactionLookup(t *testing.T) {
	var store *Store
	_, err := store.Append(context.Background(), eventing.Envelope{}, []string{"consumer"})
	if !errors.Is(err, eventing.ErrInvalidConfiguration) {
		t.Fatalf("Append() on nil Store error = %v, want ErrInvalidConfiguration", err)
	}
}

func TestNewStoreWithRunnerRejectsDifferentPool(t *testing.T) {
	storePool := new(pgxpool.Pool)
	runnerPool := new(pgxpool.Pool)

	_, err := NewStoreWithRunner(storePool, platformpostgres.NewTransactionRunner(runnerPool))
	if !errors.Is(err, eventing.ErrInvalidConfiguration) {
		t.Fatalf("NewStoreWithRunner() error = %v, want ErrInvalidConfiguration", err)
	}
}

func TestNewStoreWithRunnerAcceptsSharedPool(t *testing.T) {
	pool := new(pgxpool.Pool)
	runner := platformpostgres.NewTransactionRunner(pool)

	store, err := NewStoreWithRunner(pool, runner)
	if err != nil {
		t.Fatalf("NewStoreWithRunner() error = %v", err)
	}
	if store.runner != runner || store.pool != pool {
		t.Fatal("Store did not retain the supplied pool and shared TransactionRunner")
	}
}
