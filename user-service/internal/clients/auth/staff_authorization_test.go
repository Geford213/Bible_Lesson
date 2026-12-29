package authclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestValidateStaffLoadsAuthoritativeAuthorizationSnapshot(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Service-Token") != "user-service-test-token" {
			t.Errorf("missing internal service credential")
		}
		switch r.URL.Path {
		case "/internal/v1/auth/session/validate":
			if r.Method != http.MethodPost { t.Errorf("validate method = %s", r.Method) }
			_ = json.NewEncoder(w).Encode(StaffIdentity{
				StaffID: 77, Email: "curator@example.invalid", MFAAuthenticated: true, ExpiresAt: expires,
			})
		case "/internal/v1/auth/staff/accounts/77/authorization":
			if r.Method != http.MethodGet { t.Errorf("snapshot method = %s", r.Method) }
			if r.Header.Get("X-Contract-Version") != staffAuthorizationContractVersion {
				t.Errorf("contract version header = %q", r.Header.Get("X-Contract-Version"))
			}
			w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StaffAuthorizationSnapshot{
				APIVersion: 1, Permissions: []string{"staff.read"}, StaffID: 77, AuthStatus: "active", RoleCodes: []string{"curator"},
				AuthorizationRevision: 19, LoginEmail: "curator@example.invalid",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := New(server.URL, "user-service-test-token")
	identity, err := client.ValidateStaff(context.Background(), "live-session-token")
	if err != nil { t.Fatal(err) }
	if identity.StaffID != 77 || identity.AuthorizationRevision != 19 ||
		len(identity.Roles) != 1 || identity.Roles[0] != "curator" || len(identity.Permissions) != 1 || identity.Permissions[0] != "staff.read" {
		t.Fatalf("unexpected Auth identity/snapshot: %#v", identity)
	}
}

func TestAuthRoleCommandsUseStableIdempotencyKeyAndRevision(t *testing.T) {
	var firstKey, secondKey string
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/auth/staff/authorization/roles/grant" {
			t.Errorf("unexpected role command path: %s", r.URL.Path)
		}
		if r.Header.Get("X-Contract-Version") != staffAuthorizationContractVersion {
			t.Errorf("missing versioned Auth contract header")
		}
		var command staffRoleCommand
		if err := json.NewDecoder(r.Body).Decode(&command); err != nil { t.Fatal(err) }
		if command.APIVersion != 1 || command.ActorStaffID != 7 ||
			command.ExpectedAuthorizationRevision != 2 || command.TargetStaffID != 9 ||
			command.RoleCode != "curator" || command.IdempotencyKey == "" ||
			command.RequestID != command.IdempotencyKey || command.CorrelationID != command.IdempotencyKey {
			t.Errorf("invalid Auth role command payload: %#v", command)
		}
		calls++
		if calls == 1 { firstKey = r.Header.Get("Idempotency-Key") } else { secondKey = r.Header.Get("Idempotency-Key") }
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StaffAuthorizationSnapshot{
			APIVersion: 1, Permissions: []string{}, StaffID: 9, AuthStatus: "active", RoleCodes: []string{},
			AuthorizationRevision: 4, CommandResultingRevision: 3, LoginEmail: "target@example.invalid",
		})
	}))
	defer server.Close()

	client := New(server.URL, "user-service-test-token")
	for i := 0; i < 2; i++ {
		snapshot, err := client.GrantStaffRoleWithIdempotencyKey(context.Background(), 7, 2, 9, "curator", key)
		if err != nil { t.Fatal(err) }
		if snapshot.AuthorizationRevision != 4 || snapshot.CommandResultingRevision != 3 || len(snapshot.RoleCodes) != 0 {
			t.Fatalf("late idempotency replay must retain command result revision 3 and return current snapshot revision 4: %#v", snapshot)
		}
	}
	if calls != 2 || firstKey != key || secondKey != key {
		t.Fatalf("role command retries did not reuse idempotency key: calls=%d first=%q second=%q", calls, firstKey, secondKey)
	}
}

func TestValidateStaffFailsClosedWhenAuthSnapshotContractUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/v1/auth/session/validate" {
			_ = json.NewEncoder(w).Encode(StaffIdentity{
				StaffID: 77, Email: "curator@example.invalid", MFAAuthenticated: true,
				ExpiresAt: time.Now().Add(time.Hour),
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client := New(server.URL, "user-service-test-token")
	_, err := client.ValidateStaff(context.Background(), "live-session-token")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("ValidateStaff error = %v, want Auth snapshot contract unavailable", err)
	}
}

func TestAuthRoleCommandsReturnTypedAuthorizationRevisionConflict(t *testing.T) {
	for _, status := range []int{http.StatusConflict, http.StatusPreconditionFailed} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("method = %s, want POST", r.Method)
			}
			if r.Header.Get("X-Request-ID") == "" || r.Header.Get("X-Correlation-ID") == "" {
				t.Errorf("request/correlation IDs are required")
			}
			w.WriteHeader(status)
		}))
		client := New(server.URL, "user-service-test-token")
		_, err := client.GrantStaffRole(context.Background(), 7, 11, 9, "curator")
		server.Close()
		if !errors.Is(err, ErrAuthorizationRevisionConflict) {
			t.Errorf("status %d error = %v, want ErrAuthorizationRevisionConflict", status, err)
		}
		if errors.Is(err, ErrUnauthorized) {
			t.Errorf("status %d conflict was incorrectly reported as authentication failure", status)
		}
	}
}

func TestStaffAuthorizationSnapshotPreservesAuthHTTPStatusClasses(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{http.StatusUnauthorized, ErrUnauthorized},
		{http.StatusForbidden, ErrForbidden},
		{http.StatusNotFound, ErrNotFound},
		{http.StatusBadRequest, ErrInvalidInput},
		{http.StatusInternalServerError, ErrUnavailable},
		{http.StatusServiceUnavailable, ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("method = %s, want GET", r.Method)
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			client := New(server.URL, "user-service-test-token")
			_, err := client.GetStaffAuthorizationSnapshot(context.Background(), 77)
			if !errors.Is(err, tc.want) {
				t.Fatalf("status %d error = %v, want %v", tc.status, err, tc.want)
			}
		})
	}
}

func TestStaffRoleCommandPreservesAuthHTTPStatusClasses(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{http.StatusUnauthorized, ErrUnauthorized},
		{http.StatusForbidden, ErrForbidden},
		{http.StatusNotFound, ErrNotFound},
		{http.StatusBadRequest, ErrInvalidInput},
		{http.StatusConflict, ErrAuthorizationRevisionConflict},
		{http.StatusPreconditionFailed, ErrAuthorizationRevisionConflict},
		{http.StatusInternalServerError, ErrUnavailable},
		{http.StatusServiceUnavailable, ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method = %s, want POST", r.Method)
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			client := New(server.URL, "user-service-test-token")
			_, err := client.GrantStaffRole(context.Background(), 7, 3, 9, "curator")
			if !errors.Is(err, tc.want) {
				t.Fatalf("status %d error = %v, want %v", tc.status, err, tc.want)
			}
		})
	}
}

func TestGenericAuthHTTPErrorMappingPreservesStatusClasses(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{http.StatusUnauthorized, ErrUnauthorized},
		{http.StatusForbidden, ErrForbidden},
		{http.StatusNotFound, ErrNotFound},
		{http.StatusBadRequest, ErrInvalidInput},
		{http.StatusUnprocessableEntity, ErrInvalidInput},
		{http.StatusConflict, ErrConflict},
		{http.StatusPreconditionFailed, ErrConflict},
		{http.StatusInternalServerError, ErrUnavailable},
		{http.StatusServiceUnavailable, ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			if got := mapAuthHTTPError(tc.status); !errors.Is(got, tc.want) {
				t.Fatalf("status %d mapped to %v, want %v", tc.status, got, tc.want)
			}
		})
	}
}


func TestStaffAuthorizationSnapshotRejectsMalformedOrIncompleteContract(t *testing.T) {
	valid := `{"api_version":1,"staff_id":77,"auth_status":"active","role_codes":["curator"],"permissions":["staff.read"],"authorization_revision":9,"login_email":"staff@example.invalid"}`
	cases := []struct {
		name string
		body string
	}{
		{"missing api version", `{"staff_id":77,"auth_status":"active","role_codes":["curator"],"permissions":["staff.read"],"authorization_revision":9,"login_email":"staff@example.invalid"}`},
		{"missing permissions", `{"api_version":1,"staff_id":77,"auth_status":"active","role_codes":["curator"],"authorization_revision":9,"login_email":"staff@example.invalid"}`},
		{"null role codes", `{"api_version":1,"staff_id":77,"auth_status":"active","role_codes":null,"permissions":[],"authorization_revision":9,"login_email":"staff@example.invalid"}`},
		{"null permissions", `{"api_version":1,"staff_id":77,"auth_status":"active","role_codes":[],"permissions":null,"authorization_revision":9,"login_email":"staff@example.invalid"}`},
		{"wrong api version", `{"api_version":2,"staff_id":77,"auth_status":"active","role_codes":[],"permissions":[],"authorization_revision":9,"login_email":"staff@example.invalid"}`},
		{"wrong staff id", `{"api_version":1,"staff_id":78,"auth_status":"active","role_codes":[],"permissions":[],"authorization_revision":9,"login_email":"staff@example.invalid"}`},
		{"unknown role", `{"api_version":1,"staff_id":77,"auth_status":"active","role_codes":["root"],"permissions":[],"authorization_revision":9,"login_email":"staff@example.invalid"}`},
		{"invalid permission", `{"api_version":1,"staff_id":77,"auth_status":"active","role_codes":[],"permissions":[" Staff.Read"],"authorization_revision":9,"login_email":"staff@example.invalid"}`},
		{"trailing JSON", valid + ` {}`},
		{"oversized response", valid + strings.Repeat(" ", maxStaffAuthorizationSnapshotBytes)},
		{"unknown field", `{"api_version":1,"staff_id":77,"auth_status":"active","role_codes":[],"permissions":[],"authorization_revision":9,"login_email":"staff@example.invalid","is_admin":true}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body))}
			resp.Header.Set("Content-Type", "application/json")
			var snapshot StaffAuthorizationSnapshot
			if err := decodeAndValidateStaffAuthorizationSnapshot(resp, 77, &snapshot); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("malformed snapshot error = %v, want ErrUnavailable", err)
			}
		})
	}
}

func TestStaffAuthorizationSnapshotAcceptsCompleteVersionedContract(t *testing.T) {
	body := `{"api_version":1,"staff_id":77,"auth_status":"active","role_codes":["curator"],"permissions":["staff.read"],"authorization_revision":9,"login_email":"staff@example.invalid"}`
	resp := &http.Response{Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
	resp.Header.Set("Content-Type", "application/json; charset=utf-8")
	var snapshot StaffAuthorizationSnapshot
	if err := decodeAndValidateStaffAuthorizationSnapshot(resp, 77, &snapshot); err != nil {
		t.Fatalf("valid Auth snapshot rejected: %v", err)
	}
	if snapshot.APIVersion != 1 || snapshot.AuthorizationRevision != 9 || len(snapshot.Permissions) != 1 {
		t.Fatalf("unexpected decoded snapshot: %#v", snapshot)
	}
}


func TestStaffAuthorizationClientDoesNotForwardInternalTokenAcrossRedirect(t *testing.T) {
	const internalToken = "user-service-private-test-token"
	destinationRequests := 0
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destinationRequests++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StaffAuthorizationSnapshot{
			APIVersion: 1, StaffID: 77, AuthStatus: "active",
			RoleCodes: []string{}, Permissions: []string{},
			AuthorizationRevision: 4, LoginEmail: "staff@example.invalid",
		})
	}))
	defer destination.Close()

	var redirectToken string
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectToken = r.Header.Get("X-Internal-Service-Token")
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	client := New(redirector.URL, internalToken)
	_, err := client.GetStaffAuthorizationSnapshot(context.Background(), 77)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("redirect response error = %v, want fail-closed ErrUnavailable", err)
	}
	if redirectToken != internalToken {
		t.Fatalf("first-party Auth request did not carry User token: %q", redirectToken)
	}
	if destinationRequests != 0 {
		t.Fatalf("internal token may have been forwarded to redirect target: requests=%d", destinationRequests)
	}
	if strings.Contains(err.Error(), internalToken) {
		t.Fatal("internal service token leaked into an error response")
	}
}


func TestStaffAuthorizationSnapshotFailsClosedWhenAuthIsUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := New(server.URL, "user-service-private-test-token")
	if _, err := client.GetStaffAuthorizationSnapshot(context.Background(), 77); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Auth unavailable error = %v, want ErrUnavailable", err)
	}
}


func TestAuthRoleCommandRejectsResponseMissingCommandResultRevision(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"api_version":1,"staff_id":9,"auth_status":"active","role_codes":["curator"],"permissions":[],"authorization_revision":3,"login_email":"target@example.invalid"}`)
	}))
	defer server.Close()

	client := New(server.URL, "user-service-test-token")
	_, err := client.GrantStaffRoleWithIdempotencyKey(
		context.Background(), 7, 2, 9, "curator",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("mutation response without command_resulting_revision error = %v, want ErrUnavailable", err)
	}
}
