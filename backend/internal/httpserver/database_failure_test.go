package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteAPIErrorReturnsServiceUnavailableForPostgresConnectionFailure(t *testing.T) {
	h := handlers{logger: testLogger()}
	recorder := httptest.NewRecorder()
	err := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	h.writeAPIError(recorder, err, "load courses")

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusServiceUnavailable, recorder.Body.String())
	}
	if recorder.Body.String() != "{\"error\":\"temporarily_unavailable\"}\n" {
		t.Fatalf("unexpected public error response: %s", recorder.Body.String())
	}
}

func TestDatabaseFailureClassifierDoesNotTreatSQLConstraintAsOutage(t *testing.T) {
	if isDatabaseUnavailable(errors.New("duplicate key violates unique constraint")) {
		t.Fatal("ordinary SQL constraint error must not be classified as database outage")
	}
}


func TestDatabaseDeadlineReturnsServiceUnavailable(t *testing.T) {
	h := handlers{logger: testLogger()}
	recorder := httptest.NewRecorder()
	h.writeInternalError(recorder, context.DeadlineExceeded, "load students")

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusServiceUnavailable, recorder.Body.String())
	}
	if recorder.Body.String() != "{\"error\":\"temporarily_unavailable\"}\n" {
		t.Fatalf("unexpected public error response: %s", recorder.Body.String())
	}
}
