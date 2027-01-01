package httpapi

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
	"github.com/Quantum103/Tele_arch/user-service/internal/middleware"
)

func TestStaffCreateIdempotencyKeyRequiresStableClientSuppliedHeader(t *testing.T) {
	valid := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		name string
		values []string
		want string
		ok bool
	}{
		{name: "valid", values: []string{valid}, want: valid, ok: true},
		{name: "uppercase normalized", values: []string{strings.ToUpper(valid)}, want: valid, ok: true},
		{name: "missing", values: nil, ok: false},
		{name: "duplicate", values: []string{valid, valid}, ok: false},
		{name: "short", values: []string{valid[:63]}, ok: false},
		{name: "non hex", values: []string{strings.Repeat("g", 64)}, ok: false},
		{name: "blank", values: []string{" "}, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/v1/staff/admin/staff", nil)
			for _, value := range tc.values {
				r.Header.Add("Idempotency-Key", value)
			}
			got, ok := staffCreateIdempotencyKey(r)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("got (%q, %t), want (%q, %t)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestStaffCreateHandlerRejectsMalformedIdempotencyKeyBeforeOnboarding(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC()
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/v1/auth/session/validate":
			_ = json.NewEncoder(w).Encode(authclient.StaffIdentity{
				StaffID: 5, Email: "admin@example.invalid", DisplayName: "Admin",
				MFAAuthenticated: true, ExpiresAt: expires,
			})
		case "/internal/v1/auth/staff/accounts/5/authorization":
			_ = json.NewEncoder(w).Encode(authclient.StaffAuthorizationSnapshot{
				APIVersion: 1, StaffID: 5, AuthStatus: "active",
				RoleCodes: []string{"administrator"}, Permissions: []string{"staff.manage"},
				AuthorizationRevision: 11, LoginEmail: "admin@example.invalid",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer authServer.Close()

	client := authclient.New(authServer.URL, "user-service-test-token")
	// Management is deliberately nil: a missing key must be rejected before
	// any User/Auth onboarding dependency can be called.
	handler := middleware.StaffSession(client, http.HandlerFunc((&Server{}).staffCreateAccount))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/staff/admin/staff",
		strings.NewReader(`{"display_name":"New curator","email":"curator@example.invalid","role_code":"curator"}`))
	request.Host = "example.com"
	request.RemoteAddr = "192.0.2.10:12345"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://example.com")
	request.Header.Set("X-CSRF-Token", "csrf-value")
	request.Header.Set("Idempotency-Key", "malformed")
	request.AddCookie(&http.Cookie{Name: "staff_session", Value: "opaque-auth-session"})
	request.AddCookie(&http.Cookie{Name: "staff_csrf", Value: "csrf-value"})

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("staff create without Idempotency-Key returned %d, want 400; body=%s",
			response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "invalid_idempotency_key") {
		t.Fatalf("missing-key error response = %q, want invalid_idempotency_key", response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}


 
func TestLegacyStaffCreateIdempotencyKeyIsDeterministicAndActorScoped(t *testing.T) {
	input := staffCreateAccountRequest{
		DisplayName: "  New curator  ",
		Email:       " Curator@Example.Invalid ",
		RoleCode:    "curator",
	}
	first := legacyStaffCreateIdempotencyKey(5, input)
	retry := legacyStaffCreateIdempotencyKey(5, staffCreateAccountRequest{
		DisplayName: "New curator",
		Email:       "curator@example.invalid",
		RoleCode:    "curator",
	})
	otherActor := legacyStaffCreateIdempotencyKey(6, input)
	otherPayload := legacyStaffCreateIdempotencyKey(5, staffCreateAccountRequest{
		DisplayName: "Another curator",
		Email:       "curator@example.invalid",
		RoleCode:    "curator",
	})

	if len(first) != 64 {
		t.Fatalf("legacy key length = %d, want 64", len(first))
	}
	if first != retry {
		t.Fatalf("normalized legacy retry key changed: first=%q retry=%q", first, retry)
	}
	if first == otherActor {
		t.Fatal("legacy operation key was shared between different administrators")
	}
	if first == otherPayload {
		t.Fatal("legacy operation key was shared between different request payloads")
	}
	if _, err := hex.DecodeString(first); err != nil {
		t.Fatalf("legacy operation key is not hexadecimal: %v", err)
	}
}
