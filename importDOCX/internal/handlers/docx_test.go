package handlers

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/importDOCX/internal/client"
)

func TestAuthorizeAdministratorForwardsCSRFPairToAuth(t *testing.T) {
	var sawAuthRequest bool
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuthRequest = true
		if got := r.Header.Get("X-Internal-Service-Token"); got != "service-secret" {
			t.Errorf("internal token = %q, want service-secret", got)
		}
		if got := r.Header.Get("X-CSRF-Token"); got != "csrf-value" {
			t.Errorf("X-CSRF-Token = %q, want csrf-value", got)
		}
		cookies := r.Cookies()
		if len(cookies) != 1 || cookies[0].Name != staffCSRFCookieName || cookies[0].Value != "csrf-value" {
			t.Errorf("Auth cookies = %#v, want only staff_csrf=csrf-value", cookies)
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
		_ = json.NewEncoder(w).Encode(client.StaffIdentity{
			StaffID: 42, Email: "admin@example.test", Roles: []string{"administrator"},
			ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
		})
	}))
	defer authServer.Close()

	auth, err := client.NewAuthClient(authServer.URL, "service-secret", authServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{auth: auth, logger: slog.Default()}
	req := httptest.NewRequest(http.MethodPost, "https://example.test/api/v1/staff/admin/import/docx/preview", nil)
	req.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "opaque-session"})
	req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "csrf-value"})
	req.Header.Set("X-CSRF-Token", "csrf-value")
	req.Header.Set("Origin", "https://example.test")
	response := httptest.NewRecorder()

	identity, ok := handler.authorizeAdministrator(response, req)
	if !ok || identity.StaffID != 42 {
		t.Fatalf("authorizeAdministrator = (%+v, %v), response=%d %s", identity, ok, response.Code, response.Body.String())
	}
	if !sawAuthRequest {
		t.Fatal("Auth Service was not called")
	}
}
