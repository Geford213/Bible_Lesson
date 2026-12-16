package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeStaffAuditDB struct {
	execErr   error
	execCalls int
	query     string
	args      []any
}

func (db *fakeStaffAuditDB) Ping(context.Context) error { return nil }

func (db *fakeStaffAuditDB) Exec(
	_ context.Context,
	query string,
	args ...any,
) (pgconn.CommandTag, error) {
	db.execCalls++
	db.query = query
	db.args = append([]any(nil), args...)
	return pgconn.CommandTag{}, db.execErr
}

func TestStaffSessionMiddlewarePersistsAuthenticatedActions(t *testing.T) {
	db := &fakeStaffAuditDB{}
	identity := domain.StaffSessionIdentity{
		StaffID: 41, Email: "admin@example.test",
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	h := handlers{database: db, staffAuth: authAPI, logger: testLogger()}

	handler := h.staffSessionMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(
		http.MethodGet,
		"https://admin.example.test/api/v1/staff/admin/staff?password=must-not-be-recorded",
		nil,
	)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "session-secret"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
	if db.execCalls != 1 {
		t.Fatalf("audit inserts = %d, want 1", db.execCalls)
	}
	if got, ok := db.args[0].(int64); !ok || got != identity.StaffID {
		t.Fatalf("actor id = %#v, want %d", db.args[0], identity.StaffID)
	}
	if got := db.args[2]; got != "success" {
		t.Fatalf("outcome = %#v, want success", got)
	}
	if got := db.args[3]; got != http.MethodGet {
		t.Fatalf("method = %#v, want GET", got)
	}
	if got := db.args[4]; got != "/api/v1/staff/admin/staff" {
		t.Fatalf("stored path = %#v; query string must not be stored", got)
	}
	for _, arg := range db.args {
		value := fmt.Sprint(arg)
		for _, secret := range []string{"password=must-not-be-recorded", "session-secret"} {
			if strings.Contains(value, secret) {
				t.Fatalf("audit record leaked %q", secret)
			}
		}
	}
}

func TestStaffSessionMiddlewareAuditsUnauthenticatedAdminAccess(t *testing.T) {
	db := &fakeStaffAuditDB{}
	h := handlers{database: db, staffAuth: &fakeStaffAuthAPI{}, logger: testLogger()}
	handler := h.staffSessionMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("unauthenticated request reached protected handler")
	}))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/staff/admin/staff", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
	if db.execCalls != 1 {
		t.Fatalf("audit inserts = %d, want 1", db.execCalls)
	}
	if db.args[0] != nil || db.args[2] != "denied" {
		t.Fatalf("unauthenticated audit record actor/outcome = %#v/%#v", db.args[0], db.args[2])
	}
}

func TestAuditPersistenceFailureDoesNotMaskCompletedAction(t *testing.T) {
	db := &fakeStaffAuditDB{execErr: errors.New("database unavailable")}
	identity := domain.StaffSessionIdentity{
		StaffID: 52, Email: "curator@example.test",
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	h := handlers{database: db, staffAuth: &fakeStaffAuthAPI{authIdentity: identity}, logger: testLogger()}
	handler := h.staffSessionMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/staff/admin/courses", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "opaque"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("audit storage error changed completed action status to %d", recorder.Code)
	}
	if db.execCalls != 1 {
		t.Fatalf("audit insert attempts = %d, want 1", db.execCalls)
	}
}

func TestStaffAuditOutcomeClassifiesDeniedAndFailure(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, "denied"},
		{http.StatusForbidden, "denied"},
		{http.StatusTooManyRequests, "denied"},
		{http.StatusBadRequest, "failure"},
		{http.StatusInternalServerError, "failure"},
		{http.StatusNoContent, "success"},
	}
	for _, test := range cases {
		if got := staffAuditOutcome(test.status); got != test.want {
			t.Errorf("staffAuditOutcome(%d) = %q, want %q", test.status, got, test.want)
		}
	}
}
