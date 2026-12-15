package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckReadiness(t *testing.T) {
	t.Run("accepts healthy backend", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()
		if err := checkReadiness(server.Client(), server.URL); err != nil {
			t.Fatalf("checkReadiness() error = %v", err)
		}
	})
	t.Run("rejects unhealthy backend", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()
		if err := checkReadiness(server.Client(), server.URL); err == nil {
			t.Fatal("checkReadiness() succeeded for HTTP 503")
		}
	})
	t.Run("rejects nil client", func(t *testing.T) {
		if err := checkReadiness(nil, "http://127.0.0.1:8080/health/ready"); err == nil {
			t.Fatal("checkReadiness() succeeded with a nil client")
		}
	})
}
