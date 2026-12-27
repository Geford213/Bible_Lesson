package servicehttp

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestRunStopsWhenParentContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, "127.0.0.1:0", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() returned error during graceful cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not return after parent cancellation")
	}
}
