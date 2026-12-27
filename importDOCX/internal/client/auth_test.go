package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestValidateSessionForwardsOnlyCSRFProofToAuth(t *testing.T) {
	var sawRequest bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRequest = true
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/auth/session/validate" {
			t.Errorf("unexpected Auth request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get(internalTokenHeader); got != "service-secret" {
			t.Errorf("internal token = %q, want service-secret", got)
		}
		if got := r.Header.Get("X-CSRF-Token"); got != "csrf-value" {
			t.Errorf("X-CSRF-Token = %q, want csrf-value", got)
		}
		cookies := r.Cookies()
		if len(cookies) != 1 || cookies[0].Name != staffCSRFCookieName || cookies[0].Value != "csrf-value" {
			t.Errorf("forwarded cookies = %#v, want only staff_csrf=csrf-value", cookies)
		}
		if _, err := r.Cookie(staffSessionCookieName); err == nil {
			t.Error("raw staff_session cookie must not be forwarded to Auth")
		}
		var payload struct {
			SessionToken string `json:"session_token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode Auth request: %v", err)
		}
		if payload.SessionToken != "opaque-session" {
			t.Errorf("session_token = %q, want opaque-session", payload.SessionToken)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StaffIdentity{
			StaffID: 42, Email: "admin@example.test", Roles: []string{"administrator"},
			ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
		})
	}))
	defer server.Close()

	auth, err := NewAuthClient(server.URL, "service-secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	identity, status, err := auth.ValidateSession(context.Background(), "opaque-session", "csrf-value", "csrf-value")
	if err != nil {
		t.Fatalf("ValidateSession: %v", err)
	}
	if status != http.StatusOK || identity.StaffID != 42 || !identity.MFAAuthenticated {
		t.Fatalf("unexpected validated identity/status: status=%d identity=%+v", status, identity)
	}
	if !sawRequest {
		t.Fatal("Auth Service was not called")
	}
}

func TestValidateSessionAllowsAuthOnlyValidationWhenNoCSRFProofIsForwarded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Values("X-CSRF-Token"); len(got) != 0 {
			t.Errorf("unexpected forwarded CSRF headers: %#v", got)
		}
		if cookies := r.Cookies(); len(cookies) != 0 {
			t.Errorf("unexpected forwarded cookies: %#v", cookies)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StaffIdentity{
			StaffID: 42, Email: "admin@example.test", ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
		})
	}))
	defer server.Close()

	auth, err := NewAuthClient(server.URL, "service-secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	identity, status, err := auth.ValidateSession(context.Background(), "opaque-session", "", "")
	if err != nil || status != http.StatusOK || identity.StaffID != 42 {
		t.Fatalf("ValidateSession result: identity=%+v status=%d err=%v", identity, status, err)
	}
}

func TestValidateSessionRejectsMismatchedCSRFPairBeforeNetwork(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("Auth Service must not be called with a mismatched CSRF pair")
	}))
	defer server.Close()

	auth, err := NewAuthClient(server.URL, "service-secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := auth.ValidateSession(context.Background(), "opaque-session", "header-token", "cookie-token"); err == nil {
		t.Fatal("expected mismatched CSRF credentials to be rejected")
	}
}

func TestAuthClientDoesNotFollowRedirects(t *testing.T) {
	var targetRequests int
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		targetRequests++
	}))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/collect", http.StatusFound)
	}))
	defer redirect.Close()

	auth, err := NewAuthClient(redirect.URL, "service-secret", redirect.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, status, err := auth.ValidateSession(context.Background(), "opaque-session", "csrf-value", "csrf-value")
	if err == nil || status != http.StatusFound {
		t.Fatalf("ValidateSession result: status=%d err=%v, want HTTP 302 rejection", status, err)
	}
	if targetRequests != 0 {
		t.Fatalf("redirect target received %d request(s), want none", targetRequests)
	}
}
