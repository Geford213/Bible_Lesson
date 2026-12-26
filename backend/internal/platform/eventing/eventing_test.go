package eventing

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func testEnvelope(t *testing.T, version int) Envelope {
	t.Helper()
	envelope, err := NewEnvelope(
		"learning.lesson_completed", version, "learning",
		"student", "student-42", map[string]any{"lesson_id": 17},
	)
	if err != nil {
		t.Fatalf("NewEnvelope() error = %v", err)
	}
	envelope.SequenceNumber = 1
	return envelope
}

func testRegistry(t *testing.T, handler Handler, maxVersion int) *Registry {
	t.Helper()
	registry := NewRegistry()
	if err := registry.Register(Consumer{
		Name:    "test-consumer",
		Handler: handler,
		Subscriptions: []Subscription{{
			EventType:  "learning.lesson_completed",
			MinVersion: 1,
			MaxVersion: maxVersion,
		}},
	}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	return registry
}

func TestEnvelopeValidatesRequiredFields(t *testing.T) {
	envelope := testEnvelope(t, 1)
	if err := envelope.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if envelope.SequenceNumber != 1 || len(envelope.Payload) == 0 {
		t.Fatalf("unexpected envelope: %+v", envelope)
	}
}

func TestEnvelopeRejectsInvalidFields(t *testing.T) {
	valid := testEnvelope(t, 1)
	tests := []struct {
		name string
		edit func(*Envelope)
	}{
		{"event id", func(e *Envelope) { e.EventID = "not-a-uuid" }},
		{"event type", func(e *Envelope) { e.EventType = "Invalid.Event" }},
		{"version", func(e *Envelope) { e.EventVersion = 0 }},
		{"producer", func(e *Envelope) { e.Producer = "" }},
		{"aggregate", func(e *Envelope) { e.AggregateID = "" }},
		{"occurred at", func(e *Envelope) { e.OccurredAt = time.Time{} }},
		{"sequence", func(e *Envelope) { e.SequenceNumber = -1 }},
		{"payload", func(e *Envelope) { e.Payload = []byte("not-json") }},
		{"payload object", func(e *Envelope) { e.Payload = []byte("[]") }},
		{"causation", func(e *Envelope) { e.CausationID = "invalid" }},
		{"metadata", func(e *Envelope) { e.Metadata = map[string]string{"Bad Key": "value"} }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			envelope := valid
			test.edit(&envelope)
			if err := envelope.Validate(); !errors.Is(err, ErrInvalidEnvelope) {
				t.Fatalf("Validate() error = %v, want ErrInvalidEnvelope", err)
			}
		})
	}
}

func TestNewEnvelopeCreatesUniqueIDsAndJSONPayload(t *testing.T) {
	first := testEnvelope(t, 1)
	second := testEnvelope(t, 1)
	if first.EventID == second.EventID {
		t.Fatal("NewEnvelope() reused an event ID")
	}
	if got := string(first.Payload); got != `{"lesson_id":17}` {
		t.Fatalf("payload = %s", got)
	}
}

func TestRegistryRejectsOverlappingOrDuplicateSubscriptions(t *testing.T) {
	registry := NewRegistry()
	handler := func(context.Context, Envelope) error { return nil }
	consumer := Consumer{
		Name:    "analytics",
		Handler: handler,
		Subscriptions: []Subscription{
			{EventType: "learning.lesson_completed", MinVersion: 1, MaxVersion: 2},
			{EventType: "learning.lesson_completed", MinVersion: 2, MaxVersion: 3},
		},
	}
	if err := registry.Register(consumer); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("Register(overlap) error = %v", err)
	}
	consumer.Subscriptions = consumer.Subscriptions[:1]
	if err := registry.Register(consumer); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := registry.Register(consumer); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("Register(duplicate) error = %v", err)
	}
}

func TestRegistryReturnsOnlyCompatibleConsumers(t *testing.T) {
	registry := NewRegistry()
	handler := func(context.Context, Envelope) error { return nil }
	for _, consumer := range []Consumer{
		{Name: "analytics", Handler: handler, Subscriptions: []Subscription{
			{EventType: "learning.lesson_completed", MinVersion: 1, MaxVersion: 1},
		}},
		{Name: "notifications", Handler: handler, Subscriptions: []Subscription{
			{EventType: "learning.lesson_completed", MinVersion: 2, MaxVersion: 3},
		}},
	} {
		if err := registry.Register(consumer); err != nil {
			t.Fatal(err)
		}
	}
	names := registry.ConsumersFor(testEnvelope(t, 2))
	if len(names) != 1 || names[0] != "notifications" {
		t.Fatalf("ConsumersFor(v2) = %v", names)
	}
}

func TestRegistryRejectsUnknownEventVersion(t *testing.T) {
	registry := testRegistry(t, func(context.Context, Envelope) error { return nil }, 1)
	_, err := registry.Resolve("test-consumer", testEnvelope(t, 2))
	if !errors.Is(err, ErrUnsupportedEventVersion) || !IsPermanent(err) {
		t.Fatalf("Resolve() error = %v, want permanent unsupported-version error", err)
	}
}

func TestRegistryRejectsUnknownConsumer(t *testing.T) {
	registry := NewRegistry()
	_, err := registry.Resolve("missing", testEnvelope(t, 1))
	if !errors.Is(err, ErrUnknownConsumer) {
		t.Fatalf("Resolve() error = %v", err)
	}
}

type memoryAppender struct {
	mu        sync.Mutex
	consumers []string
	appended  []Envelope
}

func (a *memoryAppender) Append(_ context.Context, envelope Envelope, consumers []string) (Envelope, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	envelope.SequenceNumber = int64(len(a.appended) + 1)
	a.consumers = append([]string(nil), consumers...)
	a.appended = append(a.appended, envelope)
	return envelope, nil
}

func TestProducerUsesMatchingConsumerSnapshot(t *testing.T) {
	appender := &memoryAppender{}
	registry := testRegistry(t, func(context.Context, Envelope) error { return nil }, 1)
	if err := registry.Register(Consumer{
		Name:          "notifications",
		Handler:       func(context.Context, Envelope) error { return nil },
		Subscriptions: []Subscription{{EventType: "learning.lesson_completed", MinVersion: 1, MaxVersion: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	producer, err := NewProducer(appender, registry)
	if err != nil {
		t.Fatal(err)
	}
	published, err := producer.Publish(context.Background(), testEnvelope(t, 1))
	if err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	if published.SequenceNumber != 1 {
		t.Fatalf("sequence = %d, want 1", published.SequenceNumber)
	}
	if got := fmt.Sprint(appender.consumers); got != "[notifications test-consumer]" {
		t.Fatalf("consumer snapshot = %s", got)
	}
}

func TestProducerRejectsEventsWithoutConsumers(t *testing.T) {
	producer, err := NewProducer(&memoryAppender{}, NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	_, err = producer.Publish(context.Background(), testEnvelope(t, 1))
	if !errors.Is(err, ErrNoConsumers) {
		t.Fatalf("Publish() error = %v", err)
	}
}

func TestRetryPolicyUsesFiniteCappedBackoff(t *testing.T) {
	policy := RetryPolicy{
		MaxAttempts:  4,
		InitialDelay: 100 * time.Millisecond,
		MaximumDelay: 250 * time.Millisecond,
	}
	tests := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 100 * time.Millisecond},
		{2, 200 * time.Millisecond},
		{3, 250 * time.Millisecond},
		{4, 250 * time.Millisecond},
		{10, 250 * time.Millisecond},
	}
	for _, test := range tests {
		if got := policy.Delay(test.attempt); got != test.want {
			t.Errorf("Delay(%d) = %s, want %s", test.attempt, got, test.want)
		}
	}
	if policy.Normalize().MaxAttempts != 4 {
		t.Fatal("Normalize() changed a valid attempt limit")
	}
}

type memoryDeliveryStore struct {
	mu            sync.Mutex
	deliveries    []Delivery
	failures      []error
	permanent     []bool
	processed     int
	renewOK       bool
	dispatchCount int64
}

func (s *memoryDeliveryStore) Claim(_ context.Context, consumer, worker string, limit int, _ time.Duration, _ int) ([]Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Delivery, 0)
	for len(s.deliveries) > 0 && len(out) < limit {
		item := s.deliveries[0]
		s.deliveries = s.deliveries[1:]
		item.ConsumerName = consumer
		item.WorkerID = worker
		out = append(out, item)
	}
	return out, nil
}

func (s *memoryDeliveryStore) RenewLease(context.Context, Delivery, time.Duration) (bool, error) {
	return s.renewOK, nil
}

func (s *memoryDeliveryStore) Process(ctx context.Context, delivery Delivery, handler Handler) error {
	err := handler(ctx, delivery.Event)
	if err == nil {
		s.mu.Lock()
		s.processed++
		s.mu.Unlock()
	}
	return err
}

func (s *memoryDeliveryStore) Fail(_ context.Context, _ Delivery, cause error, permanent bool, _ RetryPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = append(s.failures, cause)
	s.permanent = append(s.permanent, permanent)
	return nil
}

func (s *memoryDeliveryStore) Replay(context.Context, string, string) error { return nil }
func (s *memoryDeliveryStore) Dispatch(context.Context, int) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dispatchCount++
	return s.dispatchCount, nil
}

func newMemoryWorker(t *testing.T, store *memoryDeliveryStore, handler Handler, maxVersion int) *Worker {
	t.Helper()
	registry := testRegistry(t, handler, maxVersion)
	worker, err := NewWorker(store, registry, WorkerOptions{
		ConsumerName:  "test-consumer",
		WorkerID:      "worker-1",
		BatchSize:     10,
		PollInterval:  time.Millisecond,
		LeaseDuration: 3 * time.Second,
		Retry:         RetryPolicy{MaxAttempts: 3, InitialDelay: time.Millisecond, MaximumDelay: time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestWorkerExecutesOneClaimedDelivery(t *testing.T) {
	store := &memoryDeliveryStore{
		deliveries: []Delivery{{Event: testEnvelope(t, 1), Attempt: 1, LeaseToken: "lease"}},
		renewOK:    true,
	}
	calls := 0
	worker := newMemoryWorker(t, store, func(context.Context, Envelope) error {
		calls++
		return nil
	}, 1)
	count, err := worker.RunOnce(context.Background())
	if err != nil || count != 1 || calls != 1 || store.processed != 1 {
		t.Fatalf("RunOnce() = %d, %v; handler calls=%d processed=%d", count, err, calls, store.processed)
	}
}

func TestWorkerPanicIsRecoveredAndRecorded(t *testing.T) {
	store := &memoryDeliveryStore{
		deliveries: []Delivery{{Event: testEnvelope(t, 1), Attempt: 1, LeaseToken: "lease"}},
		renewOK:    true,
	}
	worker := newMemoryWorker(t, store, func(context.Context, Envelope) error {
		panic("test panic")
	}, 1)
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.failures) != 1 {
		t.Fatalf("failure count = %d, want 1", len(store.failures))
	}
	var panicErr *PanicError
	if !errors.As(store.failures[0], &panicErr) {
		t.Fatalf("failure = %T, want PanicError", store.failures[0])
	}
}

func TestWorkerMarksUnknownVersionPermanent(t *testing.T) {
	store := &memoryDeliveryStore{
		deliveries: []Delivery{{Event: testEnvelope(t, 2), Attempt: 1, LeaseToken: "lease"}},
		renewOK:    true,
	}
	worker := newMemoryWorker(t, store, func(context.Context, Envelope) error {
		t.Fatal("unsupported event reached the consumer")
		return nil
	}, 1)
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.failures) != 1 || !store.permanent[0] {
		t.Fatalf("failures/permanent = %d/%v", len(store.failures), store.permanent)
	}
}

func TestWorkerCancellationRecordsFailureWithDetachedContext(t *testing.T) {
	store := &memoryDeliveryStore{
		deliveries: []Delivery{{Event: testEnvelope(t, 1), Attempt: 1, LeaseToken: "lease"}},
		renewOK:    true,
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker := newMemoryWorker(t, store, func(ctx context.Context, _ Envelope) error {
		cancel()
		<-ctx.Done()
		return ctx.Err()
	}, 1)
	if _, err := worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(store.failures) != 1 {
		t.Fatalf("failure count = %d, want 1", len(store.failures))
	}
}

func TestWorkerGracefullyStopsOnCancellation(t *testing.T) {
	store := &memoryDeliveryStore{renewOK:    true}
	worker := newMemoryWorker(t, store, func(context.Context, Envelope) error { return nil }, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	time.Sleep(5 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not stop after cancellation")
	}
}

func TestDispatcherGracefullyStopsOnCancellation(t *testing.T) {
	store := &memoryDeliveryStore{}
	dispatcher, err := NewDispatcher(store, DispatcherOptions{BatchSize: 1, PollInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- dispatcher.Run(ctx) }()
	time.Sleep(5 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("dispatcher did not stop after cancellation")
	}
}

func TestWorkerRejectsNilAndUnregisteredDependencies(t *testing.T) {
	registry := NewRegistry()
	if _, err := NewWorker(nil, registry, WorkerOptions{}); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("NewWorker(nil) error = %v", err)
	}
	store := &memoryDeliveryStore{}
	if _, err := NewWorker(store, registry, WorkerOptions{ConsumerName: "missing"}); !errors.Is(err, ErrUnknownConsumer) {
		t.Fatalf("NewWorker(missing) error = %v", err)
	}
}

func TestWorkerDoesNotRunWhenAlreadyCanceled(t *testing.T) {
	store := &memoryDeliveryStore{renewOK:    true}
	worker := newMemoryWorker(t, store, func(context.Context, Envelope) error { return nil }, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	count, err := worker.RunOnce(ctx)
	if err != nil || count != 0 {
		t.Fatalf("RunOnce() = %d, %v", count, err)
	}
}

func TestPermanentErrorIsRecognized(t *testing.T) {
	if !IsPermanent(MarkPermanent(errors.New("invalid payload"))) {
		t.Fatal("MarkPermanent() was not recognized")
	}
	if IsPermanent(errors.New("temporary")) {
		t.Fatal("ordinary errors must remain retryable")
	}
}
