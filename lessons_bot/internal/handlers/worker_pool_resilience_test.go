package telegrambot

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestUpdateWorkerPoolCancelsInFlightHandlerOnShutdownDeadline(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	pool, err := NewUpdateWorkerPool(context.Background(), 1, 1, func(ctx context.Context, _ Update) bool {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return false
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := pool.Submit(context.Background(), Update{UpdateID: 1})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start processing the update")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	err = pool.Shutdown(shutdownCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() error = %v, want context deadline exceeded", err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("worker handler did not observe cancellation")
	}
	select {
	case processed := <-result:
		if processed {
			t.Fatal("cancelled update must not be acknowledged as processed")
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not publish the cancelled update result")
	}
}
