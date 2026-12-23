package application

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

const fakeQueueMaxActiveJobs = 2

type fakeWorkerJobState struct {
	job        domain.TelegraphPreparationJob
	status     string
	available  time.Time
	leaseUntil time.Time
}

type fakeWorkerQueue struct {
	mu          sync.Mutex
	jobs        map[domain.ChapterReference]*fakeWorkerJobState
	nextID      int64
	nextToken   int64
	retryDelays []time.Duration
}

func newFakeWorkerQueue() *fakeWorkerQueue {
	return &fakeWorkerQueue{jobs: make(map[domain.ChapterReference]*fakeWorkerJobState)}
}

func (q *fakeWorkerQueue) add(reference domain.ChapterReference) {
	q.nextID++
	q.jobs[reference] = &fakeWorkerJobState{
		job:       domain.TelegraphPreparationJob{ID: q.nextID, Reference: reference},
		status:    "queued",
		available: time.Now(),
	}
}

func (q *fakeWorkerQueue) Enqueue(_ context.Context, reference domain.ChapterReference) error {
	if err := reference.Validate(); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if state := q.jobs[reference]; state != nil {
		if state.status == "completed" {
			state.status = "queued"
			state.job.Attempts = 0
			state.job.LeaseToken = ""
			state.available = time.Now()
		}
		return nil
	}
	q.add(reference)
	return nil
}

func (q *fakeWorkerQueue) EnqueueIfMissing(_ context.Context, reference domain.ChapterReference) error {
	if err := reference.Validate(); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.jobs[reference] == nil {
		q.add(reference)
	}
	return nil
}

func (q *fakeWorkerQueue) Claim(ctx context.Context, leaseDuration time.Duration) (domain.TelegraphPreparationJob, error) {
	if err := ctx.Err(); err != nil {
		return domain.TelegraphPreparationJob{}, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	now := time.Now()
	active := 0
	for _, state := range q.jobs {
		if state.status == "processing" && state.leaseUntil.After(now) {
			active++
		}
	}
	if active >= fakeQueueMaxActiveJobs {
		return domain.TelegraphPreparationJob{}, domain.ErrNoPendingTelegraphJobs
	}

	var selected *fakeWorkerJobState
	for _, state := range q.jobs {
		available := state.status == "queued" && !state.available.After(now)
		expired := state.status == "processing" && !state.leaseUntil.After(now)
		if (available || expired) && (selected == nil || state.job.ID < selected.job.ID) {
			selected = state
		}
	}
	if selected == nil {
		return domain.TelegraphPreparationJob{}, domain.ErrNoPendingTelegraphJobs
	}
	q.nextToken++
	selected.job.Attempts++
	selected.job.LeaseToken = fmt.Sprintf("lease-%d", q.nextToken)
	selected.status = "processing"
	selected.leaseUntil = now.Add(leaseDuration)
	return selected.job, nil
}

func (q *fakeWorkerQueue) Complete(_ context.Context, job domain.TelegraphPreparationJob) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	state := q.jobs[job.Reference]
	if state == nil {
		return domain.ErrTelegraphLeaseConflict
	}
	if state.status != "processing" || state.job.ID != job.ID || state.job.LeaseToken != job.LeaseToken {
		return domain.ErrTelegraphLeaseConflict
	}
	state.status = "completed"
	state.job.LeaseToken = ""
	state.leaseUntil = time.Time{}
	return nil
}

func (q *fakeWorkerQueue) Retry(
	_ context.Context,
	job domain.TelegraphPreparationJob,
	delay time.Duration,
	_ error,
) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	state := q.jobs[job.Reference]
	if state == nil || state.status != "processing" || state.job.ID != job.ID ||
		state.job.LeaseToken != job.LeaseToken {
		return domain.ErrTelegraphLeaseConflict
	}
	state.status = "queued"
	state.job.LeaseToken = ""
	state.leaseUntil = time.Time{}
	// Make the retried item immediately due in tests; the requested delay is asserted separately.
	state.available = time.Now()
	q.retryDelays = append(q.retryDelays, delay)
	return nil
}

func (q *fakeWorkerQueue) markCompleted(reference domain.ChapterReference) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if state := q.jobs[reference]; state != nil {
		state.status = "completed"
		state.job.LeaseToken = ""
		state.leaseUntil = time.Time{}
	}
}

func (q *fakeWorkerQueue) snapshot() (total, completed, queued, processing int, retries []time.Duration, attempts map[domain.ChapterReference]int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	retries = append([]time.Duration(nil), q.retryDelays...)
	attempts = make(map[domain.ChapterReference]int, len(q.jobs))
	for reference, state := range q.jobs {
		total++
		attempts[reference] = state.job.Attempts
		switch state.status {
		case "completed":
			completed++
		case "queued":
			queued++
		case "processing":
			processing++
		}
	}
	return
}

func (q *fakeWorkerQueue) status(reference domain.ChapterReference) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if state := q.jobs[reference]; state != nil {
		return state.status
	}
	return ""
}

type fakeWorkerPublisher struct {
	active     atomic.Int32
	maxActive  atomic.Int32
	calls      atomic.Int32
	mu         sync.Mutex
	attempts   map[domain.ChapterReference]int
	failFirst  map[domain.ChapterReference]bool
	delay      time.Duration
	started    chan struct{}
	startOnce  sync.Once
	waitCancel bool
}

func newFakeWorkerPublisher(delay time.Duration, failFirst ...domain.ChapterReference) *fakeWorkerPublisher {
	failures := make(map[domain.ChapterReference]bool, len(failFirst))
	for _, reference := range failFirst {
		failures[reference] = true
	}
	return &fakeWorkerPublisher{
		attempts:  make(map[domain.ChapterReference]int),
		failFirst: failures,
		delay:     delay,
		started:   make(chan struct{}),
	}
}

func (p *fakeWorkerPublisher) PublishChapter(ctx context.Context, reference domain.ChapterReference) (string, error) {
	active := p.active.Add(1)
	defer p.active.Add(-1)
	p.calls.Add(1)
	for {
		maximum := p.maxActive.Load()
		if active <= maximum || p.maxActive.CompareAndSwap(maximum, active) {
			break
		}
	}
	p.startOnce.Do(func() { close(p.started) })

	p.mu.Lock()
	p.attempts[reference]++
	attempt := p.attempts[reference]
	fail := p.failFirst[reference] && attempt == 1
	p.mu.Unlock()
	if p.waitCancel {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if p.delay > 0 {
		timer := time.NewTimer(p.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-timer.C:
		}
	}
	if fail {
		return "", errors.New("temporary Telegraph API error")
	}
	return fmt.Sprintf("https://telegra.ph/book-%d-chapter-%d", reference.BookID, reference.ChapterNumber), nil
}

type fakePublishedReader struct {
	references []domain.ChapterReference
	err        error
	calls      atomic.Int32
}

func (r *fakePublishedReader) ListPublishedChapterReferences(context.Context) ([]domain.ChapterReference, error) {
	r.calls.Add(1)
	return append([]domain.ChapterReference(nil), r.references...), r.err
}

func workerTestReference(t *testing.T, bookID, chapter int) domain.ChapterReference {
	t.Helper()
	reference, err := domain.NewChapterReference(bookID, chapter, "synodal")
	if err != nil {
		t.Fatal(err)
	}
	return reference
}

func TestTelegraphWorkerProcessesJobsRetriesAndLimitsConcurrency(t *testing.T) {
	queue := newFakeWorkerQueue()
	references := make([]domain.ChapterReference, 6)
	for i := range references {
		references[i] = workerTestReference(t, 40, i+1)
		if err := queue.Enqueue(context.Background(), references[i]); err != nil {
			t.Fatal(err)
		}
	}
	publisher := newFakeWorkerPublisher(40*time.Millisecond, references[1])
	worker := NewTelegraphWorker(queue, publisher, nil, nil, 2)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		_, completed, _, _, _, _ := queue.snapshot()
		if completed == len(references) {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			total, completed, queued, processing, retries, attempts := queue.snapshot()
			t.Fatalf("worker did not finish: total=%d completed=%d queued=%d processing=%d retries=%v attempts=%v",
				total, completed, queued, processing, retries, attempts)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("worker.Run: %v", err)
	}

	total, completed, queued, processing, retries, attempts := queue.snapshot()
	if total != 6 || completed != 6 || queued != 0 || processing != 0 {
		t.Fatalf("queue totals: total=%d completed=%d queued=%d processing=%d", total, completed, queued, processing)
	}
	if attempts[references[1]] != 2 || publisher.calls.Load() != 7 {
		t.Fatalf("retry was not executed: attempts=%v calls=%d", attempts, publisher.calls.Load())
	}
	if len(retries) != 1 || retries[0] != telegraphRetryBaseDelay {
		t.Fatalf("retry delays = %v, want [%s]", retries, telegraphRetryBaseDelay)
	}
	if publisher.maxActive.Load() != 2 {
		t.Fatalf("max active publishers = %d, want 2", publisher.maxActive.Load())
	}
}

func TestTelegraphWorkerBackfillDoesNotReopenCompletedJobs(t *testing.T) {
	first := workerTestReference(t, 40, 4)
	second := workerTestReference(t, 41, 5)
	queue := newFakeWorkerQueue()
	if err := queue.Enqueue(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	queue.markCompleted(first)
	reader := &fakePublishedReader{references: []domain.ChapterReference{first, second}}
	worker := NewTelegraphWorker(queue, nil, reader, nil, 1)

	worker.enqueuePublished(context.Background())
	worker.enqueuePublished(context.Background())
	if queue.status(first) != "completed" {
		t.Fatalf("backfill reopened completed job: status=%q", queue.status(first))
	}
	if queue.status(second) != "queued" {
		t.Fatalf("missing published job was not inserted: status=%q", queue.status(second))
	}
	if reader.calls.Load() != 2 {
		t.Fatalf("reader calls = %d, want 2", reader.calls.Load())
	}
}

func TestTelegraphWorkerLeavesLeaseForExpiryOnShutdown(t *testing.T) {
	reference := workerTestReference(t, 40, 1)
	queue := newFakeWorkerQueue()
	if err := queue.Enqueue(context.Background(), reference); err != nil {
		t.Fatal(err)
	}
	publisher := newFakeWorkerPublisher(0)
	publisher.waitCancel = true
	worker := NewTelegraphWorker(queue, publisher, nil, nil, 1)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	select {
	case <-publisher.started:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("publisher did not start")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("worker.Run: %v", err)
	}
	if queue.status(reference) != "processing" {
		t.Fatalf("job status after shutdown = %q, want processing until lease expiry", queue.status(reference))
	}
	_, _, _, _, retries, _ := queue.snapshot()
	if len(retries) != 0 {
		t.Fatalf("shutdown unexpectedly retried job: %v", retries)
	}
}

func TestTelegraphRetryDelayUsesCappedExponentialBackoff(t *testing.T) {
	tests := []struct {
		attempt int
		want    time.Duration
	}{
		{attempt: 0, want: 5 * time.Second},
		{attempt: 1, want: 5 * time.Second},
		{attempt: 2, want: 10 * time.Second},
		{attempt: 3, want: 20 * time.Second},
		{attempt: 4, want: 40 * time.Second},
		{attempt: 20, want: 30 * time.Minute},
	}
	for _, test := range tests {
		if got := TelegraphRetryDelay(test.attempt); got != test.want {
			t.Errorf("TelegraphRetryDelay(%d) = %s, want %s", test.attempt, got, test.want)
		}
	}
}
