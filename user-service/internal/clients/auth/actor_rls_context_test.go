package authclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSignActorRLSContextSendsOpaqueSessionAndExactTransactionBinding(t *testing.T) {
	session := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/auth/rls-context/actor" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Internal-Service-Token") != "user-service-test-token" ||
			r.Header.Get("X-Contract-Version") != "1" ||
			r.Header.Get("X-Request-ID") != "request-123" ||
			r.Header.Get("X-Correlation-ID") != "correlation-123" {
			t.Errorf("missing Auth internal contract headers: %#v", r.Header)
		}
		var input ActorRLSContextRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if input.SessionToken != session || input.StaffID != 42 ||
			input.AuthorizationRevision != 7 || input.TransactionID != 12345 ||
			input.BackendPID != 6789 || input.Nonce != "0123456789abcdef0123456789abcdef" ||
			input.RequestID != "request-123" || input.CorrelationID != "correlation-123" {
			t.Fatalf("unexpected Auth actor context request: %#v", input)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(actorRLSContextResponse{Token: "signed-auth-actor-token"})
	}))
	defer server.Close()

	client := New(server.URL, "user-service-test-token")
	token, err := client.SignActorRLSContext(
		context.Background(),
		session,
		42,
		7,
		12345,
		6789,
		"0123456789abcdef0123456789abcdef",
		"request-123",
		"correlation-123",
	)
	if err != nil {
		t.Fatalf("SignActorRLSContext: %v", err)
	}
	if token != "signed-auth-actor-token" {
		t.Fatalf("token = %q", token)
	}
}

func TestSignActorRLSContextPreservesAuthFailureClasses(t *testing.T) {
	cases := []struct {
		status int
		want error
	}{
		{http.StatusUnauthorized, ErrUnauthorized},
		{http.StatusForbidden, ErrForbidden},
		{http.StatusBadRequest, ErrInvalidInput},
		{http.StatusConflict, ErrAuthorizationRevisionConflict},
		{http.StatusPreconditionFailed, ErrAuthorizationRevisionConflict},
		{http.StatusInternalServerError, ErrUnavailable},
		{http.StatusServiceUnavailable, ErrUnavailable},
	}
	for _, test := range cases {
		t.Run(http.StatusText(test.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
			}))
			defer server.Close()
			client := New(server.URL, "user-service-test-token")
			_, err := client.SignActorRLSContext(
				context.Background(),
				"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
				42,
				7,
				12345,
				6789,
				"0123456789abcdef0123456789abcdef",
				"request-123",
				"correlation-123",
			)
			if !errors.Is(err, test.want) {
				t.Fatalf("status %d error = %v, want %v", test.status, err, test.want)
			}
		})
	}
}

func TestSignActorRLSContextRejectsIncompleteIdentityBeforeNetworkCall(t *testing.T) {
	var called bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer server.Close()
	client := New(server.URL, "user-service-test-token")
	_, err := client.SignActorRLSContext(context.Background(), "", 42, 7, 12345, 6789,
		"0123456789abcdef0123456789abcdef", "request-123", "correlation-123")
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("error = %v, want ErrInvalidInput", err)
	}
	if called {
		t.Fatal("invalid actor identity reached Auth")
	}
}
