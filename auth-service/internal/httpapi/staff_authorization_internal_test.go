package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type staffAuthorizationContractTestAPI struct {
	AuthAPI
	snapshot domain.StaffAuthorizationSnapshot
	snapshotErr error
	commandErr error
	called bool
	operation string
	actorID int64
	targetID int64
	roleCode string
	idempotencyKey string
	requestID string
	correlationID string
	expectedRevision int64
}

func (a *staffAuthorizationContractTestAPI) GetStaffAuthorizationSnapshot(_ context.Context, _ int64) (domain.StaffAuthorizationSnapshot, error) {
	a.called = true
	return a.snapshot, a.snapshotErr
}

func (a *staffAuthorizationContractTestAPI) GrantStaffRoleWithMetadata(
	_ context.Context, actorID, targetID int64, roleCode, key, requestID, correlationID string, revision int64,
) (domain.StaffAuthorizationSnapshot, error) {
	a.capture("grant", actorID, targetID, roleCode, key, requestID, correlationID, revision)
	return a.snapshot, a.commandErr
}

func (a *staffAuthorizationContractTestAPI) RevokeStaffRoleWithMetadata(
	_ context.Context, actorID, targetID int64, roleCode, key, requestID, correlationID string, revision int64,
) (domain.StaffAuthorizationSnapshot, error) {
	a.capture("revoke", actorID, targetID, roleCode, key, requestID, correlationID, revision)
	return a.snapshot, a.commandErr
}

func (a *staffAuthorizationContractTestAPI) capture(
	operation string, actorID, targetID int64, roleCode, key, requestID, correlationID string, revision int64,
) {
	a.called = true
	a.operation = operation
	a.actorID = actorID
	a.targetID = targetID
	a.roleCode = roleCode
	a.idempotencyKey = key
	a.requestID = requestID
	a.correlationID = correlationID
	a.expectedRevision = revision
}

func newStaffAuthorizationContractHandler(api *staffAuthorizationContractTestAPI) http.Handler {
	return NewHandler(api, Config{
		InternalServiceTokens: map[string]string{"user-service": "test-internal-token"},
	})
}

func setStaffAuthorizationReadHeaders(request *http.Request) {
	request.Header.Set("X-Internal-Service-Token", "test-internal-token")
	request.Header.Set("X-Contract-Version", "1")
	request.Header.Set("X-Request-ID", "request-123")
	request.Header.Set("X-Correlation-ID", "correlation-123")
}

func TestUserServiceAuthorizationSnapshotResponseContract(t *testing.T) {
	api := &staffAuthorizationContractTestAPI{
		snapshot: domain.StaffAuthorizationSnapshot{
			StaffID: 42, AccountStatus: "active", AuthorizationRevision: 7,
			Roles: []string{"administrator", "curator"},
			Permissions: []string{"staff.manage"},
			LoginEmail: "staff@example.test",
		},
	}
	request := httptest.NewRequest(http.MethodGet,
		"/internal/v1/auth/staff/accounts/42/authorization", nil)
	setStaffAuthorizationReadHeaders(request)
	recorder := httptest.NewRecorder()

	newStaffAuthorizationContractHandler(api).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("snapshot status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var got userServiceStaffAuthorizationSnapshotResponse
	if err := json.NewDecoder(recorder.Body).Decode(&got); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if got.APIVersion != 1 || got.StaffID != 42 || got.AuthStatus != "active" ||
		got.AuthorizationRevision != 7 || got.LoginEmail != "staff@example.test" ||
		len(got.RoleCodes) != 2 || got.RoleCodes[0] != "administrator" {
		t.Fatalf("unexpected User Service snapshot DTO: %#v", got)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("snapshot response must not be cached")
	}
}

func TestUserServiceAuthorizationSnapshotRequiresInternalAuthentication(t *testing.T) {
	api := &staffAuthorizationContractTestAPI{}
	request := httptest.NewRequest(http.MethodGet,
		"/internal/v1/auth/staff/accounts/42/authorization", nil)
	request.Header.Set("X-Contract-Version", "1")
	request.Header.Set("X-Request-ID", "request-123")
	request.Header.Set("X-Correlation-ID", "correlation-123")
	recorder := httptest.NewRecorder()

	newStaffAuthorizationContractHandler(api).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized && recorder.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated internal request status = %d, want 401/403", recorder.Code)
	}
	if api.called {
		t.Fatal("unauthenticated caller reached the Auth API")
	}
}

func TestUserServiceGrantRoleUsesExpectedCommandContract(t *testing.T) {
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	api := &staffAuthorizationContractTestAPI{
		snapshot: domain.StaffAuthorizationSnapshot{
			StaffID: 200, AccountStatus: "active", AuthorizationRevision: 5,
			CommandResultingRevision: 5, Roles: []string{"curator"}, LoginEmail: "target@example.test",
		},
	}
	input := userServiceStaffRoleCommandRequest{
		APIVersion: 1, ActorStaffID: 100, ExpectedAuthorizationRevision: 4,
		TargetStaffID: 200, RoleCode: "curator", IdempotencyKey: key,
		RequestID: key, CorrelationID: key,
	}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost,
		"/internal/v1/auth/staff/authorization/roles/grant", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Internal-Service-Token", "test-internal-token")
	request.Header.Set("X-Contract-Version", "1")
	request.Header.Set("Idempotency-Key", key)
	request.Header.Set("X-Request-ID", key)
	request.Header.Set("X-Correlation-ID", key)
	recorder := httptest.NewRecorder()

	newStaffAuthorizationContractHandler(api).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("grant status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if !api.called || api.operation != "grant" || api.actorID != 100 ||
		api.targetID != 200 || api.roleCode != "curator" ||
		api.idempotencyKey != key || api.requestID != key ||
		api.correlationID != key || api.expectedRevision != 4 {
		t.Fatalf("Auth service received wrong command: %#v", api)
	}
	var got userServiceStaffAuthorizationSnapshotResponse
	if err := json.NewDecoder(recorder.Body).Decode(&got); err != nil {
		t.Fatalf("decode grant response: %v", err)
	}
	if got.StaffID != 200 || got.AuthorizationRevision != 5 ||
		got.CommandResultingRevision != 5 || got.LoginEmail != "target@example.test" {
		t.Fatalf("unexpected grant snapshot: %#v", got)
	}
}

func TestUserServiceRevokeRoleRoutesToRevokeCommand(t *testing.T) {
	key := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	api := &staffAuthorizationContractTestAPI{
		snapshot: domain.StaffAuthorizationSnapshot{
			StaffID: 200, AccountStatus: "active", AuthorizationRevision: 6,
			CommandResultingRevision: 6, Roles: []string{"administrator"}, LoginEmail: "target@example.test",
		},
	}
	input := userServiceStaffRoleCommandRequest{
		APIVersion: 1, ActorStaffID: 100, ExpectedAuthorizationRevision: 5,
		TargetStaffID: 200, RoleCode: "curator", IdempotencyKey: key,
		RequestID: key, CorrelationID: key,
	}
	body, _ := json.Marshal(input)
	request := httptest.NewRequest(http.MethodPost,
		"/internal/v1/auth/staff/authorization/roles/revoke", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Internal-Service-Token", "test-internal-token")
	request.Header.Set("X-Contract-Version", "1")
	request.Header.Set("Idempotency-Key", key)
	request.Header.Set("X-Request-ID", key)
	request.Header.Set("X-Correlation-ID", key)
	recorder := httptest.NewRecorder()

	newStaffAuthorizationContractHandler(api).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !api.called || api.operation != "revoke" {
		t.Fatalf("revoke request: status=%d called=%t operation=%q body=%s",
			recorder.Code, api.called, api.operation, recorder.Body.String())
	}
}

func TestUserServiceRoleCommandRejectsMismatchedIdempotencyHeader(t *testing.T) {
	key := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	input := userServiceStaffRoleCommandRequest{
		APIVersion: 1, ActorStaffID: 1, ExpectedAuthorizationRevision: 1,
		TargetStaffID: 2, RoleCode: "curator", IdempotencyKey: key,
		RequestID: key, CorrelationID: key,
	}
	body, _ := json.Marshal(input)
	api := &staffAuthorizationContractTestAPI{}
	request := httptest.NewRequest(http.MethodPost,
		"/internal/v1/auth/staff/authorization/roles/grant", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Internal-Service-Token", "test-internal-token")
	request.Header.Set("X-Contract-Version", "1")
	request.Header.Set("Idempotency-Key", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	request.Header.Set("X-Request-ID", key)
	request.Header.Set("X-Correlation-ID", key)
	recorder := httptest.NewRecorder()

	newStaffAuthorizationContractHandler(api).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || api.called {
		t.Fatalf("mismatched idempotency key: status=%d called=%t body=%s", recorder.Code, api.called, recorder.Body.String())
	}
}

func TestUserServiceRoleCommandMapsForbiddenActorTo403(t *testing.T) {
	key := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	input := userServiceStaffRoleCommandRequest{
		APIVersion: 1, ActorStaffID: 10, ExpectedAuthorizationRevision: 1,
		TargetStaffID: 20, RoleCode: "curator", IdempotencyKey: key,
		RequestID: key, CorrelationID: key,
	}
	body, _ := json.Marshal(input)
	api := &staffAuthorizationContractTestAPI{commandErr: domain.ErrForbidden}
	request := httptest.NewRequest(http.MethodPost,
		"/internal/v1/auth/staff/authorization/roles/grant", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Internal-Service-Token", "test-internal-token")
	request.Header.Set("X-Contract-Version", "1")
	request.Header.Set("Idempotency-Key", key)
	request.Header.Set("X-Request-ID", key)
	request.Header.Set("X-Correlation-ID", key)
	recorder := httptest.NewRecorder()

	newStaffAuthorizationContractHandler(api).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || !api.called ||
		!errors.Is(api.commandErr, domain.ErrForbidden) {
		t.Fatalf("forbidden actor response: status=%d called=%t body=%s",
			recorder.Code, api.called, recorder.Body.String())
	}
}


func TestUserServiceAuthorizationSnapshotReturnsNotFoundForUnknownStaff(t *testing.T) {
	api := &staffAuthorizationContractTestAPI{snapshotErr: domain.ErrNotFound}
	request := httptest.NewRequest(http.MethodGet,
		"/internal/v1/auth/staff/accounts/999999999/authorization", nil)
	setStaffAuthorizationReadHeaders(request)
	recorder := httptest.NewRecorder()

	newStaffAuthorizationContractHandler(api).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound || !api.called {
		t.Fatalf("unknown staff snapshot: status=%d called=%t body=%s",
			recorder.Code, api.called, recorder.Body.String())
	}
}


func TestUserServiceAuthorizationSnapshotRejectsWrongInternalServiceCredential(t *testing.T) {
	api := &staffAuthorizationContractTestAPI{}
	request := httptest.NewRequest(http.MethodGet,
		"/internal/v1/auth/staff/accounts/42/authorization", nil)
	request.Header.Set("X-Internal-Service-Token", "wrong-service-token")
	request.Header.Set("X-Contract-Version", "1")
	request.Header.Set("X-Request-ID", "request-123")
	request.Header.Set("X-Correlation-ID", "correlation-123")
	recorder := httptest.NewRecorder()

	newStaffAuthorizationContractHandler(api).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized && recorder.Code != http.StatusForbidden {
		t.Fatalf("wrong internal credential status = %d, want 401/403", recorder.Code)
	}
	if api.called {
		t.Fatal("request with wrong service credential reached the Auth API")
	}
	if strings.Contains(recorder.Body.String(), "wrong-service-token") {
		t.Fatal("internal credential was reflected in the HTTP response")
	}
}
