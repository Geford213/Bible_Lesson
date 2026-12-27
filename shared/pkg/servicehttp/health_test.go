package servicehttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLivenessIsIndependentFromReadinessDependencies(t *testing.T) {
	live := httptest.NewRecorder()
	LiveHandler("example-service").ServeHTTP(live, httptest.NewRequest(http.MethodGet, "/health/live", nil))
	if live.Code != http.StatusOK {
		t.Fatalf("liveness status = %d, want 200", live.Code)
	}

	ready := httptest.NewRecorder()
	ReadinessHandler("example-service", func(*http.Request) error {
		return errors.New("temporary dependency outage")
	}).ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if ready.Code != http.StatusServiceUnavailable {
		t.Fatalf("readiness status = %d, want 503", ready.Code)
	}
}

func TestReadinessRequiresConfiguredDependencyCheck(t *testing.T) {
	recorder := httptest.NewRecorder()
	ReadyHandler("example-service").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("readiness status = %d, want 503", recorder.Code)
	}
}
