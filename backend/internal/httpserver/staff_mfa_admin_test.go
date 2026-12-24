package httpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

type fakeStaffMFAResetManagementAPI struct {
	calls           int
	actorID         int64
	targetID        int64
	sessionToken    string
	currentPassword string
	totpCode        string
	email           string
	reason          string
	err             error
}

func (f *fakeStaffMFAResetManagementAPI) ListStaffAccounts(context.Context, int64) ([]identityapi.StaffAccount, error) {
	return []identityapi.StaffAccount{}, nil
}
func (f *fakeStaffMFAResetManagementAPI) CreateStaffAccount(context.Context, int64, string, string, string) (identityapi.CreatedStaffAccount, error) {
	return identityapi.CreatedStaffAccount{}, nil
}
func (f *fakeStaffMFAResetManagementAPI) ListStudents(context.Context, int64) ([]domain.AdminStudent, error) {
	return []domain.AdminStudent{}, nil
}
func (f *fakeStaffMFAResetManagementAPI) AssignCurator(context.Context, int64, int64, int64) error {
	return nil
}
func (f *fakeStaffMFAResetManagementAPI) EndCuratorAssignment(context.Context, int64, int64) error {
	return nil
}
func (f *fakeStaffMFAResetManagementAPI) SetAccountStatus(context.Context, int64, int64, string) error {
	return nil
}
func (f *fakeStaffMFAResetManagementAPI) ResetPassword(context.Context, int64, int64) (string, error) {
	return "", nil
}
func (f *fakeStaffMFAResetManagementAPI) ResetStaffMFAWithToken(
	_ context.Context, actorID, targetID int64, sessionToken string,
	currentPassword, totpCode, email, reason string,
) error {
	f.calls++
	f.actorID, f.targetID, f.sessionToken = actorID, targetID, sessionToken
	f.currentPassword, f.totpCode = currentPassword, totpCode
	f.email, f.reason = email, reason
	return f.err
}

func newStaffMFAResetRequest(handler http.Handler, targetID int64, body string, csrf string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost,
		"http://admin.example.test/api/v1/staff/admin/staff/"+strconvFormatInt(targetID)+"/reset-mfa",
		strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://admin.example.test")
	if csrf != "" {
		request.Header.Set("X-CSRF-Token", csrf)
	}
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "test-session-token"})
	request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "test-csrf-token"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func strconvFormatInt(value int64) string {
	return fmt.Sprintf("%d", value)
}

func TestStaffMFARestEndpointRequiresAdminMFAAndCSRF(t *testing.T) {
	tests := []struct {
		name          string
		roles         []string
		mfa           bool
		expiresAt     time.Time
		csrfHeader    string
		wantStatus    int
		wantCallCount int
	}{
		{name: "administrator with MFA session and CSRF", roles: []string{"administrator"}, mfa: true, expiresAt: time.Now().Add(time.Hour), csrfHeader: "test-csrf-token", wantStatus: http.StatusNoContent, wantCallCount: 1},
		{name: "ordinary employee", roles: nil, mfa: true, expiresAt: time.Now().Add(time.Hour), csrfHeader: "test-csrf-token", wantStatus: http.StatusForbidden},
		{name: "curator", roles: []string{"curator"}, mfa: true, expiresAt: time.Now().Add(time.Hour), csrfHeader: "test-csrf-token", wantStatus: http.StatusForbidden},
		{name: "administrator session without MFA", roles: []string{"administrator"}, mfa: false, expiresAt: time.Now().Add(time.Hour), csrfHeader: "test-csrf-token", wantStatus: http.StatusForbidden},
		{name: "expired session", roles: []string{"administrator"}, mfa: true, expiresAt: time.Now().Add(-time.Minute), csrfHeader: "test-csrf-token", wantStatus: http.StatusUnauthorized},
		{name: "missing CSRF header", roles: []string{"administrator"}, mfa: true, expiresAt: time.Now().Add(time.Hour), csrfHeader: "", wantStatus: http.StatusForbidden},
		{name: "wrong CSRF header", roles: []string{"administrator"}, mfa: true, expiresAt: time.Now().Add(time.Hour), csrfHeader: "attacker-token", wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authAPI := &fakeStaffAuthAPI{authIdentity: domain.StaffSessionIdentity{
				StaffID: 1, DisplayName: "Admin", Email: "admin@example.test",
				Roles: tt.roles, CSRFTokenHash: auth.HashToken("test-csrf-token"),
				ExpiresAt: tt.expiresAt, MFAAuthenticated: tt.mfa,
			}}
			management := &fakeStaffMFAResetManagementAPI{}
			handler := newHandlerWithManagement(fakePinger{}, testLogger(), nil, authAPI, nil, management, true, newStaffLoginLimiter())
			body := `{"current_password":"Correct admin password for reset","totp_code":"123456","confirmation_email":"target@example.test","reason":"Устройство сотрудника утеряно"}`
			recorder := newStaffMFAResetRequest(handler, 2, body, tt.csrfHeader)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if management.calls != tt.wantCallCount {
				t.Fatalf("ResetStaffMFA calls = %d, want %d", management.calls, tt.wantCallCount)
			}
			if tt.wantCallCount == 1 {
				if management.actorID != 1 || management.targetID != 2 ||
					management.sessionToken != "test-session-token" ||
					management.currentPassword != "Correct admin password for reset" ||
					management.totpCode != "123456" ||
					management.email != "target@example.test" ||
					management.reason != "Устройство сотрудника утеряно" {
					t.Fatalf("unexpected reset arguments: %+v", management)
				}
			}
		})
	}
}

func TestStaffMFARestEndpointRejectsInvalidReauthentication(t *testing.T) {
	authAPI := &fakeStaffAuthAPI{authIdentity: domain.StaffSessionIdentity{
		StaffID: 1, Email: "admin@example.test", Roles: []string{"administrator"},
		CSRFTokenHash: auth.HashToken("test-csrf-token"),
		ExpiresAt:     time.Now().Add(time.Hour), MFAAuthenticated: true,
	}}
	management := &fakeStaffMFAResetManagementAPI{err: errInvalidMFAReauthentication}
	handler := newHandlerWithManagement(fakePinger{}, testLogger(), nil, authAPI, nil, management, true, newStaffLoginLimiter())
	body := `{"current_password":"wrong password","totp_code":"000000","confirmation_email":"target@example.test","reason":"Устройство сотрудника утеряно"}`
	recorder := newStaffMFAResetRequest(handler, 2, body, "test-csrf-token")
	if recorder.Code != http.StatusUnauthorized || !strings.Contains(recorder.Body.String(), "invalid_mfa_reauthentication") {
		t.Fatalf("invalid reauthentication response = %d %s, want 401 invalid_mfa_reauthentication", recorder.Code, recorder.Body.String())
	}
	if management.calls != 1 {
		t.Fatalf("ResetStaffMFA calls = %d, want 1", management.calls)
	}
}

func TestStaffMFARestEndpointRejectsSelfResetAndReturnsCooldown(t *testing.T) {
	authAPI := &fakeStaffAuthAPI{authIdentity: domain.StaffSessionIdentity{
		StaffID: 1, Email: "admin@example.test", Roles: []string{"administrator"},
		CSRFTokenHash: auth.HashToken("test-csrf-token"),
		ExpiresAt:     time.Now().Add(time.Hour), MFAAuthenticated: true,
	}}
	management := &fakeStaffMFAResetManagementAPI{}
	handler := newHandlerWithManagement(fakePinger{}, testLogger(), nil, authAPI, nil, management, true, newStaffLoginLimiter())
	body := `{"confirmation_email":"admin@example.test","reason":"Устройство администратора утеряно"}`
	self := newStaffMFAResetRequest(handler, 1, body, "test-csrf-token")
	if self.Code != http.StatusBadRequest || management.calls != 0 {
		t.Fatalf("self-reset status/calls = %d/%d, want 400/0", self.Code, management.calls)
	}

	management.err = domain.ErrRateLimited
	limited := newStaffMFAResetRequest(handler, 2,
		`{"current_password":"Correct admin password for reset","totp_code":"123456","confirmation_email":"target@example.test","reason":"Устройство сотрудника утеряно"}`,
		"test-csrf-token")
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") != "60" {
		t.Fatalf("rate-limited response = %d Retry-After=%q body=%s",
			limited.Code, limited.Header().Get("Retry-After"), limited.Body.String())
	}
	if management.calls != 1 {
		t.Fatalf("ResetStaffMFA calls = %d, want 1", management.calls)
	}
}

func TestStaffMFARestEndpointRejectsInvalidSessionAndConfirmationBody(t *testing.T) {
	authAPI := &fakeStaffAuthAPI{
		authIdentity: domain.StaffSessionIdentity{
			StaffID: 1, Email: "admin@example.test", Roles: []string{"administrator"},
			CSRFTokenHash: auth.HashToken("test-csrf-token"),
			ExpiresAt:     time.Now().Add(time.Hour), MFAAuthenticated: true,
		},
		authErr: errInvalidStaffSession,
	}
	management := &fakeStaffMFAResetManagementAPI{}
	handler := newHandlerWithManagement(fakePinger{}, testLogger(), nil, authAPI, nil, management, true, newStaffLoginLimiter())
	recorder := newStaffMFAResetRequest(handler, 2,
		`{"current_password":"Correct admin password for reset","totp_code":"123456","confirmation_email":"target@example.test","reason":"Устройство сотрудника утеряно"}`,
		"test-csrf-token")
	if recorder.Code != http.StatusUnauthorized || management.calls != 0 {
		t.Fatalf("invalid session status/calls = %d/%d, want 401/0", recorder.Code, management.calls)
	}
}
