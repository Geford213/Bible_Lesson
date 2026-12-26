package main

import (
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdownApplicationWaitsForStartedWorkers(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})}
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		_ = server.Serve(listener)
	}()

	workerDone := make(chan struct{})
	releaseWorker := make(chan struct{})
	go func() {
		<-releaseWorker
		close(workerDone)
	}()

	shutdownDone := make(chan error, 1)
	go func() {
		shutdownDone <- shutdownApplication(server, serverDone, applicationWorkers{
			analyticsDone: workerDone,
		})
	}()

	select {
	case <-serverDone:
	case <-time.After(2 * time.Second):
		close(releaseWorker)
		t.Fatal("HTTP server did not stop")
	}

	select {
	case err := <-shutdownDone:
		close(releaseWorker)
		t.Fatalf("shutdown returned before a started worker stopped: %v", err)
	case <-time.After(25 * time.Millisecond):
	}

	close(releaseWorker)
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("shutdownApplication() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not finish after the worker stopped")
	}
}
