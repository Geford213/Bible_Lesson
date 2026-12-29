package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
	"github.com/Quantum103/Tele_arch/user-service/internal/middleware"
)

func TestStaffActorIDComesFromAuthValidatedServerContextNotRequestBody(t *testing.T) {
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
			if r.Header.Get("X-Contract-Version") != "1" {
				t.Errorf("snapshot contract version = %q", r.Header.Get("X-Contract-Version"))
			}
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
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actorID, err := staffID(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		writeJSON(w, http.StatusOK, map[string]int64{"actor_staff_id": actorID})
	})
	handler := middleware.StaffSession(client, next)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/staff/admin/staff/9/roles",
		strings.NewReader(`{"actor_staff_id":999,"role_code":"curator"}`))
	request.AddCookie(&http.Cookie{Name: "staff_session", Value: "opaque-auth-session"})
	request.AddCookie(&http.Cookie{Name: "staff_csrf", Value: "csrf-value"})
	request.Header.Set("Origin", "http://example.com")
	request.Header.Set("X-CSRF-Token", "csrf-value")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("staff session middleware status=%d body=%s", response.Code, response.Body.String())
	}
	var payload map[string]int64
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode actor context response: %v", err)
	}
	if payload["actor_staff_id"] != 5 {
		t.Fatalf("actor ID came from request instead of Auth-validated context: %+v", payload)
	}
}
