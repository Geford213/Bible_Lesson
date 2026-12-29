package authclient

import (
	"context"
	"encoding/json"
	"errors"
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
			w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StaffAuthorizationSnapshot{
				APIVersion: 1, Permissions: []string{}, StaffID: 77, AuthStatus: "active", RoleCodes: []string{"curator"},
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
		len(identity.Roles) != 1 || identity.Roles[0] != "curator" {
		t.Fatalf("unexpected Auth identity/snapshot: %#v", identity)
	}
}

func TestAuthRoleCommandsUseStableIdempotencyKeyAndRevision(t *testing.T) {
	var firstKey, secondKey string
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
			command.ExpectedAuthorizationRevision != 11 || command.TargetStaffID != 9 ||
			command.RoleCode != "curator" || command.IdempotencyKey == "" ||
			command.RequestID != command.IdempotencyKey || command.CorrelationID != command.IdempotencyKey {
			t.Errorf("invalid Auth role command payload: %#v", command)
		}
		calls++
		if calls == 1 { firstKey = r.Header.Get("Idempotency-Key") } else { secondKey = r.Header.Get("Idempotency-Key") }
		_ = json.NewEncoder(w).Encode(StaffAuthorizationSnapshot{
			APIVersion: 1, Permissions: []string{}, StaffID: 9, AuthStatus: "active", RoleCodes: []string{"curator"},
			AuthorizationRevision: 2, LoginEmail: "target@example.invalid",
		})
	}))
	defer server.Close()

	client := New(server.URL, "user-service-test-token")
	for i := 0; i < 2; i++ {
		snapshot, err := client.GrantStaffRole(context.Background(), 7, 11, 9, "curator")
		if err != nil { t.Fatal(err) }
		if snapshot.AuthorizationRevision != 2 { t.Fatalf("target revision = %d, want 2 (independent of actor revision 11)", snapshot.AuthorizationRevision) }
	}
	if calls != 2 || firstKey == "" || firstKey != secondKey {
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
