package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type actorRLSContextTestAPI struct {
	AuthAPI
	token string
	err error
	called bool
	sessionToken string
	staffID int64
	revision int64
	transactionID int64
	backendPID int32
	nonce string
	requestID string
	correlationID string
}

func (a *actorRLSContextTestAPI) SignActorRLSContext(
	_ context.Context,
	sessionToken string,
	staffID, revision, transactionID int64,
	backendPID int32,
	nonce, requestID, correlationID string,
) (string, error) {
	a.called = true
	a.sessionToken = sessionToken
	a.staffID = staffID
	a.revision = revision
	a.transactionID = transactionID
	a.backendPID = backendPID
	a.nonce = nonce
	a.requestID = requestID
	a.correlationID = correlationID
	return a.token, a.err
}

func actorRLSRequest() signActorRLSContextRequest {
	return signActorRLSContextRequest{
		SessionToken: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		StaffID: 42,
		AuthorizationRevision: 7,
		TransactionID: 12345,
		BackendPID: 6789,
		Nonce: "0123456789abcdef0123456789abcdef",
		RequestID: "req-actor-123",
		CorrelationID: "corr-actor-123",
	}
}

func actorRLSHandler(api *actorRLSContextTestAPI) http.Handler {
	return NewHandler(api, Config{
		InternalServiceTokens: map[string]string{"user-service": "test-internal-token"},
	})
}

func actorRLSHTTPRequest(t *testing.T, input signActorRLSContextRequest, authenticated bool) *http.Request {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/auth/rls-context/actor", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Contract-Version", "1")
	request.Header.Set("X-Request-ID", input.RequestID)
	request.Header.Set("X-Correlation-ID", input.CorrelationID)
	if authenticated {
		request.Header.Set("X-Internal-Service-Token", "test-internal-token")
	}
	return request
}

func TestActorRLSContextSigningRequiresInternalAuthentication(t *testing.T) {
	api := &actorRLSContextTestAPI{token: "signed-token"}
	recorder := httptest.NewRecorder()
	actorRLSHandler(api).ServeHTTP(recorder, actorRLSHTTPRequest(t, actorRLSRequest(), false))
	if recorder.Code != http.StatusUnauthorized && recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 401/403", recorder.Code)
	}
	if api.called {
		t.Fatal("unauthenticated caller reached the Auth signer")
	}
}

func TestActorRLSContextSigningForwardsSessionAndTransactionBinding(t *testing.T) {
	api := &actorRLSContextTestAPI{token: "auth-signed-actor-token"}
	input := actorRLSRequest()
	recorder := httptest.NewRecorder()
	actorRLSHandler(api).ServeHTTP(recorder, actorRLSHTTPRequest(t, input, true))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if !api.called || api.sessionToken != input.SessionToken ||
		api.staffID != input.StaffID || api.revision != input.AuthorizationRevision ||
		api.transactionID != input.TransactionID || api.backendPID != input.BackendPID ||
		api.nonce != input.Nonce || api.requestID != input.RequestID ||
		api.correlationID != input.CorrelationID {
		t.Fatalf("Auth signer did not receive the validated session request and transaction binding: %#v", api)
	}
	var response signActorRLSContextResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Token != api.token || recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected actor RLS response: %#v", response)
	}
}

func TestActorRLSContextSigningRejectsInvalidBindingBeforeCallingAuth(t *testing.T) {
	api := &actorRLSContextTestAPI{token: "signed-token"}
	input := actorRLSRequest()
	input.BackendPID = 0
	recorder := httptest.NewRecorder()
	actorRLSHandler(api).ServeHTTP(recorder, actorRLSHTTPRequest(t, input, true))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", recorder.Code, recorder.Body.String())
	}
	if api.called {
		t.Fatal("invalid transaction binding reached the Auth signer")
	}
}
