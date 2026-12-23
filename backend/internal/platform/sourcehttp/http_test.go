package sourcehttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchJSONRejectsNonSuccessWithoutExposingBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "private upstream response", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	var result map[string]any
	err := FetchJSON(context.Background(), server.Client(), server.URL, "TestSource", &result)
	if err == nil || strings.Contains(err.Error(), "private upstream response") {
		t.Fatalf("expected safe HTTP status error, got %v", err)
	}
}

func TestFetchJSONRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", MaxResponseSize+1)))
	}))
	defer server.Close()

	var result map[string]any
	err := FetchJSON(context.Background(), server.Client(), server.URL, "TestSource", &result)
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge, got %v", err)
	}
}

func TestFetchJSONPropagatesCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()

	var result map[string]any
	err := FetchJSON(ctx, server.Client(), server.URL, "TestSource", &result)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	got, err := NormalizeBaseURL(" https://api.example.test/v1/ ", "https://fallback.test")
	if err != nil {
		t.Fatalf("NormalizeBaseURL: %v", err)
	}
	if got != "https://api.example.test/v1" {
		t.Fatalf("unexpected normalized URL %q", got)
	}
	if _, err := NormalizeBaseURL("file:///tmp/source", ""); !errors.Is(err, ErrInvalidBaseURL) {
		t.Fatalf("expected ErrInvalidBaseURL, got %v", err)
	}
}
