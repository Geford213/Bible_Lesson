package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type fakeStaffAuthAPI struct {
	loginResult  service.StaffLoginResult
	loginErr     error
	loginCalls   int
	authIdentity domain.StaffSessionIdentity
	authErr      error
	authCalls    int
	authToken    string
	logoutToken  string
	logoutErr    error
	logoutCalls  int

	sessions             []domain.StaffSessionInfo
	listSessionsErr      error
	listSessionsCalls    int
	listSessionsStaffID  int64
	listSessionsToken    string
	revokeSessionErr     error
	revokeSessionCalls   int
	revokeSessionStaffID int64
	revokeSessionID      int64
	revokeSessionToken   string
	revokeSessionCurrent bool
	revokeOthersErr      error
	revokeOthersCalls    int
	revokeOthersStaffID  int64
	revokeOthersToken    string
	revokeOthersCount    int64
}

func (f *fakeStaffAuthAPI) Login(_ context.Context, email, password string) (service.StaffLoginResult, error) {
	f.loginCalls++
	if email == "" || password == "" {
		return service.StaffLoginResult{}, service.ErrInvalidStaffCredentials
	}
	return f.loginResult, f.loginErr
}

func (f *fakeStaffAuthAPI) AuthenticateSession(_ context.Context, token string) (domain.StaffSessionIdentity, error) {
	f.authCalls++
	f.authToken = token
	return f.authIdentity, f.authErr
}

func (f *fakeStaffAuthAPI) Logout(_ context.Context, token string) error {
	f.logoutCalls++
	f.logoutToken = token
	return f.logoutErr
}

func (f *fakeStaffAuthAPI) ListSessions(_ context.Context, identity domain.StaffSessionIdentity, token string) ([]domain.StaffSessionInfo, error) {
	f.listSessionsCalls++
	f.listSessionsStaffID, f.listSessionsToken = identity.StaffID, token
	return f.sessions, f.listSessionsErr
}

func (f *fakeStaffAuthAPI) RevokeSession(_ context.Context, staffID, sessionID int64, token string) (bool, error) {
	f.revokeSessionCalls++
	f.revokeSessionStaffID, f.revokeSessionID, f.revokeSessionToken = staffID, sessionID, token
	return f.revokeSessionCurrent, f.revokeSessionErr
}

func (f *fakeStaffAuthAPI) RevokeOtherSessions(_ context.Context, staffID int64, token string) (int64, error) {
	f.revokeOthersCalls++
	f.revokeOthersStaffID, f.revokeOthersToken = staffID, token
	return f.revokeOthersCount, f.revokeOthersErr
}

type credentialLookupStaffAuthStore struct {
	byEmail map[string]domain.StaffCredentials
}

func (s *credentialLookupStaffAuthStore) GetCredentialsByEmail(_ context.Context, email string) (domain.StaffCredentials, error) {
	credentials, ok := s.byEmail[email]
	if !ok {
		return domain.StaffCredentials{}, domain.ErrNotFound
	}
	return credentials, nil
}

func (*credentialLookupStaffAuthStore) CreateSession(context.Context, domain.StaffSession) error {
	return errors.New("unexpected session creation during invalid login")
}

func (*credentialLookupStaffAuthStore) GetActiveSessionByTokenHash(context.Context, [32]byte) (domain.StaffSessionIdentity, error) {
	return domain.StaffSessionIdentity{}, domain.ErrNotFound
}

func (*credentialLookupStaffAuthStore) RevokeSessionByTokenHash(context.Context, [32]byte) error {
	return nil
}

type fakeStaffMFAAuthAPI struct {
	*fakeStaffAuthAPI
	verifyResult      service.StaffLoginResult
	verifyErr         error
	verifyCalls       int
	verifiedChallenge string
	verifiedCode      string
	challengeEmailErr error
	challengeLookups  int
	deviceIP          string
	deviceUserAgent   string
}

func (f *fakeStaffMFAAuthAPI) MFAChallengeEmail(_ context.Context, _ string) (string, error) {
	f.challengeLookups++
	if f.challengeEmailErr != nil {
		return "", f.challengeEmailErr
	}
	if f.verifyResult.Email != "" {
		return f.verifyResult.Email, nil
	}
	return "", service.ErrInvalidMFACode
}

func (f *fakeStaffMFAAuthAPI) VerifyMFA(_ context.Context, challenge, code string) (service.StaffLoginResult, error) {
	f.verifyCalls++
	f.verifiedChallenge, f.verifiedCode = challenge, code
	return f.verifyResult, f.verifyErr
}

func (f *fakeStaffMFAAuthAPI) VerifyMFAWithDevice(
	_ context.Context, challenge, code, userAgent, ipAddress string,
) (service.StaffLoginResult, error) {
	f.verifyCalls++
	f.verifiedChallenge, f.verifiedCode = challenge, code
	f.deviceUserAgent, f.deviceIP = userAgent, ipAddress
	return f.verifyResult, f.verifyErr
}

func TestStaffLoginRejectsPasswordOnlySessionEvenForLegacyAuthAPI(t *testing.T) {
	api := &fakeStaffAuthAPI{loginResult: service.StaffLoginResult{
		StaffID: 7, DisplayName: "Admin", Email: "admin@example.test",
		SessionToken: "raw-session-secret", CSRFToken: "raw-csrf-secret", ExpiresAt: time.Now().Add(12 * time.Hour),
	}}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login",
		strings.NewReader(`{"email":"admin@example.test","password":"correct horse battery staple"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("password-only login status = %d, want 503; body=%s", recorder.Code, recorder.Body.String())
	}
	if api.loginCalls != 1 || len(recorder.Result().Cookies()) != 0 {
		t.Fatalf("legacy login calls/cookies = %d/%d, want 1/0", api.loginCalls, len(recorder.Result().Cookies()))
	}
	if strings.Contains(recorder.Body.String(), "raw-session-secret") || strings.Contains(recorder.Body.String(), "raw-csrf-secret") {
		t.Fatal("password-only session credentials leaked in response")
	}
}

func TestStaffLoginReturnsChallengeWithoutIssuingSession(t *testing.T) {
	api := &fakeStaffMFAAuthAPI{fakeStaffAuthAPI: &fakeStaffAuthAPI{loginResult: service.StaffLoginResult{
		MFARequired: true, MFAEnrollment: true, MFAChallengeToken: strings.Repeat("A", 43),
		TOTPSecret: "JBSWY3DPEHPK3PXP",
		TOTPUri:    "otpauth://totp/Staff:user@example.test?secret=JBSWY3DPEHPK3PXP&period=30",
	}}}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login",
		strings.NewReader(`{"email":"admin@example.test","password":"correct horse battery staple"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("MFA challenge status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if len(recorder.Result().Cookies()) != 0 {
		t.Fatal("password step issued session cookies before MFA verification")
	}
	if !strings.Contains(recorder.Body.String(), `"mfa_required":true`) || !strings.Contains(recorder.Body.String(), "otpauth://totp/") {
		t.Fatalf("MFA enrollment challenge missing from response: %s", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "raw-session-secret") {
		t.Fatal("MFA challenge response leaked a session token")
	}
}
func TestStaffLoginDoesNotHardLockAccountAfterDistributedPasswordFailures(t *testing.T) {
	limiter := newStaffLoginLimiter()
	const email = "admin@example.test"
	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, _, allowed := limiter.beginPasswordAuthentication(
			fmt.Sprintf("distributed-source-%d", attempt+1), email,
		)
		if !allowed {
			t.Fatalf("distributed password precondition %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}

	api := &fakeStaffMFAAuthAPI{fakeStaffAuthAPI: &fakeStaffAuthAPI{loginResult: service.StaffLoginResult{
		MFARequired: true, MFAEnrollment: true, MFAChallengeToken: strings.Repeat("A", 43),
		TOTPSecret: "JBSWY3DPEHPK3PXP",
		TOTPUri:    "otpauth://totp/Staff:user@example.test?secret=JBSWY3DPEHPK3PXP&period=30",
	}}}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, limiter, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login",
		strings.NewReader(`{"email":"admin@example.test","password":"correct horse battery staple"}`))
	request.RemoteAddr = "198.51.100.45:1234"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("valid password after distributed failures status = %d, want 200; body=%s",
			recorder.Code, recorder.Body.String())
	}
	if api.loginCalls != 1 {
		t.Fatalf("password authentication calls = %d, want 1; password throttle must not hard-lock account",
			api.loginCalls)
	}
	if len(recorder.Result().Cookies()) != 0 {
		t.Fatal("password-authenticated MFA challenge should not issue session cookies")
	}
}

func TestStaffLoginReturnsSameExternalResponseForUnknownWrongAndInactiveAccounts(t *testing.T) {
	const (
		correctPassword   = "correct password for staff test"
		candidatePassword = "deliberately wrong password"
	)
	passwordHash, err := auth.HashPassword(correctPassword)
	if err != nil {
		t.Fatalf("hash fixture password: %v", err)
	}
	store := &credentialLookupStaffAuthStore{byEmail: map[string]domain.StaffCredentials{
		"wrong@example.test": {
			ID: 1, Email: "wrong@example.test", PasswordHash: passwordHash, AccountStatus: "active",
		},
		"inactive@example.test": {
			ID: 2, Email: "inactive@example.test", PasswordHash: passwordHash, AccountStatus: "inactive",
		},
	}}
	tests := []struct {
		name  string
		email string
	}{
		{name: "unknown email", email: "unknown@example.test"},
		{name: "wrong password", email: "wrong@example.test"},
		{name: "inactive account", email: "inactive@example.test"},
	}
	var baselineStatus int
	var baselineBody string
	for index, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := service.NewStaffAuthService(store)
			handler := NewHandlerWithStaffAuthAndLoginLimiter(
				fakePinger{}, testLogger(), nil, api, newStaffLoginLimiter(), true,
			)
			request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login",
				strings.NewReader(fmt.Sprintf(`{"email":%q,"password":%q}`, tt.email, candidatePassword)))
			request.RemoteAddr = "198.51.100.91:1234"
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Origin", "https://admin.example.test")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusUnauthorized || recorder.Body.String() != "{\"error\":\"invalid_credentials\"}\n" {
				t.Fatalf("status/body = %d/%q, want generic invalid_credentials", recorder.Code, recorder.Body.String())
			}
			if len(recorder.Result().Cookies()) != 0 {
				t.Fatal("failed login unexpectedly set authentication cookies")
			}
			if index == 0 {
				baselineStatus = recorder.Code
				baselineBody = recorder.Body.String()
			} else if recorder.Code != baselineStatus || recorder.Body.String() != baselineBody {
				t.Fatalf("external response = %d/%q, want %d/%q",
					recorder.Code, recorder.Body.String(), baselineStatus, baselineBody)
			}
		})
	}
}

func TestStaffLoginRejectsInvalidCredentialsGenerically(t *testing.T) {
	api := &fakeStaffAuthAPI{loginErr: service.ErrInvalidStaffCredentials}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	request := httptest.NewRequest(http.MethodPost, "http://admin.example.test/api/v1/staff/auth/login",
		strings.NewReader(`{"email":"unknown@example.test","password":"wrong"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized || !strings.Contains(recorder.Body.String(), "invalid_credentials") {
		t.Fatalf("status/body = %d/%q, want generic invalid_credentials", recorder.Code, recorder.Body.String())
	}
	if len(recorder.Result().Cookies()) != 0 {
		t.Fatal("failed login unexpectedly set authentication cookies")
	}
}

func TestStaffLoginRejectsMalformedOrCrossOriginRequests(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		contentType string
		origin      string
		wantStatus  int
	}{
		{name: "malformed json", body: `{"email":`, contentType: "application/json", wantStatus: http.StatusBadRequest},
		{name: "unknown field", body: `{"email":"a","password":"b","role":"administrator"}`, contentType: "application/json", wantStatus: http.StatusBadRequest},
		{name: "wrong content type", body: `{}`, contentType: "text/plain", wantStatus: http.StatusUnsupportedMediaType},
		{name: "cross origin", body: `{"email":"a","password":"b"}`, contentType: "application/json", origin: "https://attacker.example", wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeStaffAuthAPI{}
			handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
			request := httptest.NewRequest(http.MethodPost, "http://admin.example.test/api/v1/staff/auth/login", strings.NewReader(tt.body))
			request.Header.Set("Content-Type", tt.contentType)
			if tt.origin != "" {
				request.Header.Set("Origin", tt.origin)
			} else {
				request.Header.Set("Origin", "http://admin.example.test")
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if api.loginCalls != 0 {
				t.Fatal("invalid request reached authentication service")
			}
		})
	}
}

func TestStaffLogoutRevokesSessionAndClearsCookies(t *testing.T) {
	api := &fakeStaffAuthAPI{authIdentity: domain.StaffSessionIdentity{
		StaffID: 7, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken("raw-csrf-secret"), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/logout", nil)
	request.Header.Set("Origin", "https://admin.example.test")
	request.Header.Set("X-CSRF-Token", "raw-csrf-secret")
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "raw-session-secret"})
	request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "raw-csrf-secret"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusNoContent, recorder.Body.String())
	}
	if api.logoutCalls != 1 || api.logoutToken != "raw-session-secret" {
		t.Fatalf("logout service call = (%d, %q), want (1, token)", api.logoutCalls, api.logoutToken)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 3 {
		t.Fatalf("clear-cookie count = %d, want session, root CSRF and legacy CSRF cookies", len(cookies))
	}
	sessionCleared, rootCSRFCleared, legacyCSRFCleared := false, false, false
	for _, cookie := range cookies {
		if cookie.MaxAge != -1 || cookie.Value != "" || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
			t.Errorf("cookie not securely expired: %+v", cookie)
		}
		switch {
		case cookie.Name == staffSessionCookieName && cookie.Path == staffAuthCookiePath:
			sessionCleared = true
			if !cookie.HttpOnly {
				t.Error("cleared session cookie did not retain HttpOnly")
			}
		case cookie.Name == staffCSRFCookieName && cookie.Path == staffCSRFCookiePath:
			rootCSRFCleared = true
			if cookie.HttpOnly {
				t.Error("cleared root CSRF cookie must remain readable by the SPA")
			}
		case cookie.Name == staffCSRFCookieName && cookie.Path == staffAuthCookiePath:
			legacyCSRFCleared = true
		default:
			t.Errorf("unexpected cleared authentication cookie: %+v", cookie)
		}
	}
	if !sessionCleared || !rootCSRFCleared || !legacyCSRFCleared {
		t.Errorf("not all session/CSRF cookie paths were cleared: session=%v root=%v legacy=%v",
			sessionCleared, rootCSRFCleared, legacyCSRFCleared)
	}
}

func TestStaffLogoutRetainsCookiesWhenRevocationFailsAndAllowsRetry(t *testing.T) {
	api := &fakeStaffAuthAPI{
		logoutErr: errors.New("database unavailable"),
		authIdentity: domain.StaffSessionIdentity{
			StaffID: 7, Email: "admin@example.test",
			CSRFTokenHash: auth.HashToken("raw-csrf-secret"), ExpiresAt: time.Now().Add(time.Hour),
			MFAAuthenticated: true,
		},
	}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, false)
	newRequest := func() *http.Request {
		request := httptest.NewRequest(http.MethodPost, "http://admin.example.test/api/v1/staff/auth/logout", nil)
		request.Header.Set("Origin", "http://admin.example.test")
		request.Header.Set("X-CSRF-Token", "raw-csrf-secret")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "raw-session-secret"})
		request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "raw-csrf-secret"})
		return request
	}

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, newRequest())
	if first.Code != http.StatusInternalServerError {
		t.Fatalf("first logout status = %d, want %d", first.Code, http.StatusInternalServerError)
	}
	if got := first.Result().Cookies(); len(got) != 0 {
		t.Fatalf("first logout attempt changed browser cookies: %+v; session revocation failed", got)
	}
	if got := first.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("first logout attempt emitted Set-Cookie despite revocation failure: %v", got)
	}
	if api.authCalls != 1 || api.logoutCalls != 1 || api.logoutToken != "raw-session-secret" {
		t.Fatalf("first logout calls = authenticate:%d revoke:%d token:%q, want 1/1/presented token",
			api.authCalls, api.logoutCalls, api.logoutToken)
	}

	// A transient storage failure must not make the session token unavailable
	// to the browser. The same logout request can therefore be retried.
	api.logoutErr = nil
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, newRequest())
	if second.Code != http.StatusNoContent {
		t.Fatalf("retry logout status = %d, want %d; body=%s", second.Code, http.StatusNoContent, second.Body.String())
	}
	if api.authCalls != 2 || api.logoutCalls != 2 || api.logoutToken != "raw-session-secret" {
		t.Fatalf("retry logout calls = authenticate:%d revoke:%d token:%q, want 2/2/same token",
			api.authCalls, api.logoutCalls, api.logoutToken)
	}

	cookies := second.Result().Cookies()
	if len(cookies) != 3 {
		t.Fatalf("successful retry emitted %d clearing cookies, want session, root CSRF and legacy CSRF", len(cookies))
	}
	sessionCleared, rootCSRFCleared, legacyCSRFCleared := false, false, false
	for _, cookie := range cookies {
		if cookie.MaxAge != -1 || cookie.Value != "" || cookie.SameSite != http.SameSiteStrictMode || cookie.Secure {
			t.Errorf("cookie not correctly expired after confirmed revocation: %+v", cookie)
		}
		switch {
		case cookie.Name == staffSessionCookieName && cookie.Path == staffAuthCookiePath:
			sessionCleared = true
			if !cookie.HttpOnly {
				t.Errorf("session cookie deletion attributes do not match issuance: %+v", cookie)
			}
		case cookie.Name == staffCSRFCookieName && cookie.Path == staffCSRFCookiePath:
			rootCSRFCleared = true
			if cookie.HttpOnly {
				t.Errorf("root CSRF cookie deletion attributes do not match issuance: %+v", cookie)
			}
		case cookie.Name == staffCSRFCookieName && cookie.Path == staffAuthCookiePath:
			legacyCSRFCleared = true
			if cookie.HttpOnly {
				t.Errorf("legacy CSRF cookie deletion attributes do not match issuance: %+v", cookie)
			}
		default:
			t.Errorf("unexpected cleared authentication cookie: %+v", cookie)
		}
	}
	if !sessionCleared || !rootCSRFCleared || !legacyCSRFCleared {
		t.Errorf("not all session/CSRF cookie paths were cleared: session=%v root=%v legacy=%v",
			sessionCleared, rootCSRFCleared, legacyCSRFCleared)
	}
}

func TestStaffLogoutPreservesCookiesWhenSessionLookupFails(t *testing.T) {
	api := &fakeStaffAuthAPI{
		authErr: errors.New("database unavailable"),
		authIdentity: domain.StaffSessionIdentity{
			StaffID: 7, Email: "admin@example.test",
			CSRFTokenHash: auth.HashToken("raw-csrf-secret"), ExpiresAt: time.Now().Add(time.Hour),
			MFAAuthenticated: true,
		},
	}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, false)
	request := httptest.NewRequest(http.MethodPost, "http://admin.example.test/api/v1/staff/auth/logout", nil)
	request.Header.Set("Origin", "http://admin.example.test")
	request.Header.Set("X-CSRF-Token", "raw-csrf-secret")
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "raw-session-secret"})
	request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "raw-csrf-secret"})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("session lookup failure status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if got := recorder.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("session lookup failure emitted Set-Cookie before revocation was attempted: %v", got)
	}
	if api.logoutCalls != 0 {
		t.Fatalf("Logout calls = %d, want 0 when session lookup failed", api.logoutCalls)
	}
}

func TestStaffLogoutRejectsCrossOriginBeforeRevoking(t *testing.T) {
	api := &fakeStaffAuthAPI{}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/logout", nil)
	request.Header.Set("Origin", "https://attacker.example")
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "raw-session-secret"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden || api.logoutCalls != 0 {
		t.Fatalf("status/calls = %d/%d, want 403/0", recorder.Code, api.logoutCalls)
	}
}

func cookieNames(cookies []*http.Cookie) []string {
	names := make([]string, 0, len(cookies))
	for _, cookie := range cookies {
		names = append(names, cookie.Name)
	}
	return names
}

func TestStaffMeRequiresValidSession(t *testing.T) {
	api := &fakeStaffAuthAPI{authErr: service.ErrInvalidStaffSession}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	request := httptest.NewRequest(http.MethodGet, "https://admin.example.test/api/v1/staff/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized || !strings.Contains(recorder.Body.String(), "unauthorized") {
		t.Fatalf("status/body = %d/%q, want generic unauthorized", recorder.Code, recorder.Body.String())
	}
}

func TestStaffMeReturnsValidatedIdentityWithoutSecrets(t *testing.T) {
	api := &fakeStaffAuthAPI{authIdentity: domain.StaffSessionIdentity{
		StaffID: 12, DisplayName: "Curator", Email: "curator@example.test",
		CSRFTokenHash: auth.HashToken("csrf-secret"), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	request := httptest.NewRequest(http.MethodGet, "https://admin.example.test/api/v1/staff/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "curator@example.test") || strings.Contains(recorder.Body.String(), "csrf-secret") {
		t.Fatalf("unexpected /me response: %s", recorder.Body.String())
	}
	if api.authCalls != 1 {
		t.Fatalf("AuthenticateSession calls = %d, want 1", api.authCalls)
	}
}

func TestStaffSessionMiddlewareProtectsUnsafeMethodsWithOriginAndCSRF(t *testing.T) {
	csrf := "csrf-secret"
	validIdentity := domain.StaffSessionIdentity{
		StaffID: 12, DisplayName: "Curator", Email: "curator@example.test",
		CSRFTokenHash: auth.HashToken(csrf), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	tests := []struct {
		name       string
		origin     string
		csrfCookie string
		csrfHeader string
		authErr    error
		withoutMFA bool
		wantStatus int
	}{
		{name: "valid request", origin: "https://admin.example.test", csrfCookie: csrf, csrfHeader: csrf, wantStatus: http.StatusNoContent},
		{name: "missing origin", csrfCookie: csrf, csrfHeader: csrf, wantStatus: http.StatusForbidden},
		{name: "cross origin", origin: "https://attacker.example", csrfCookie: csrf, csrfHeader: csrf, wantStatus: http.StatusForbidden},
		{name: "missing CSRF header", origin: "https://admin.example.test", csrfCookie: csrf, wantStatus: http.StatusForbidden},
		{name: "cookie/header mismatch", origin: "https://admin.example.test", csrfCookie: "other", csrfHeader: csrf, wantStatus: http.StatusForbidden},
		{name: "unknown session", origin: "https://admin.example.test", csrfCookie: csrf, csrfHeader: csrf, authErr: service.ErrInvalidStaffSession, wantStatus: http.StatusUnauthorized},
		{name: "session without completed MFA", origin: "https://admin.example.test", csrfCookie: csrf, csrfHeader: csrf, withoutMFA: true, wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			identity := validIdentity
			if tt.withoutMFA {
				identity.MFAAuthenticated = false
			}
			api := &fakeStaffAuthAPI{authIdentity: identity, authErr: tt.authErr}
			h := handlers{logger: testLogger(), staffAuth: api, cookieSecure: true}
			called := false
			protected := h.staffSessionMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusNoContent)
			}))
			request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/protected", nil)
			if tt.origin != "" {
				request.Header.Set("Origin", tt.origin)
			}
			if tt.csrfHeader != "" {
				request.Header.Set("X-CSRF-Token", tt.csrfHeader)
			}
			request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
			if tt.csrfCookie != "" {
				request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: tt.csrfCookie})
			}
			recorder := httptest.NewRecorder()
			protected.ServeHTTP(recorder, request)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if called != (tt.wantStatus == http.StatusNoContent) {
				t.Fatalf("protected handler called = %v for status %d", called, recorder.Code)
			}
		})
	}
}

func TestStaffLoginRateLimitsRepeatedFailures(t *testing.T) {
	api := &fakeStaffAuthAPI{loginErr: service.ErrInvalidStaffCredentials}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)

	makeRequest := func() *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login",
			strings.NewReader(`{"email":"admin@example.test","password":"wrong"}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	for attempt := 0; attempt < staffLoginAccountFailureLimit; attempt++ {
		response := makeRequest()
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want %d; body=%s", attempt+1, response.Code, http.StatusUnauthorized, response.Body.String())
		}
	}
	response := makeRequest()
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("blocked attempt status = %d, want %d; body=%s", response.Code, http.StatusTooManyRequests, response.Body.String())
	}
	if api.loginCalls != staffLoginAccountFailureLimit {
		t.Fatalf("authentication service calls = %d, want %d; blocked request reached service", api.loginCalls, staffLoginAccountFailureLimit)
	}
	if response.Header().Get("Retry-After") == "" {
		t.Fatal("rate-limited response is missing Retry-After")
	}
	if !strings.Contains(response.Body.String(), "rate_limited") {
		t.Fatalf("rate-limit response body = %q, want generic rate_limited", response.Body.String())
	}
}

func TestRegisteredStaffRoutesHaveExpectedGuards(t *testing.T) {
	api := &fakeStaffAuthAPI{loginErr: service.ErrInvalidStaffCredentials, authErr: service.ErrInvalidStaffSession}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		content    string
		wantStatus int
	}{
		{name: "login requires same origin", method: http.MethodPost, path: "/api/v1/staff/auth/login", body: `{"email":"a@example.test","password":"bad-password"}`, content: "application/json", wantStatus: http.StatusForbidden},
		{name: "me requires session", method: http.MethodGet, path: "/api/v1/staff/auth/me", wantStatus: http.StatusUnauthorized},
		{name: "session list requires session", method: http.MethodGet, path: "/api/v1/staff/auth/sessions", wantStatus: http.StatusUnauthorized},
		{name: "revoke session requires session", method: http.MethodDelete, path: "/api/v1/staff/auth/sessions/12", wantStatus: http.StatusUnauthorized},
		{name: "revoke others requires session", method: http.MethodPost, path: "/api/v1/staff/auth/sessions/revoke-others", wantStatus: http.StatusUnauthorized},
		{name: "logout requires same origin", method: http.MethodPost, path: "/api/v1/staff/auth/logout", wantStatus: http.StatusForbidden},
		{name: "admin namespace requires session before route resolution", method: http.MethodPost, path: "/api/v1/staff/admin/courses", wantStatus: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(tt.method, "https://admin.example.test"+tt.path, strings.NewReader(tt.body))
			if tt.content != "" {
				request.Header.Set("Content-Type", tt.content)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
		})
	}
	if api.loginCalls != 0 {
		t.Fatalf("login service invoked %d times despite missing Origin", api.loginCalls)
	}
	if api.logoutCalls != 0 {
		t.Fatalf("logout service invoked %d times despite missing Origin", api.logoutCalls)
	}
}

func TestStaffAdminRBACRequiresAdministratorForAuthoringDataAndWrites(t *testing.T) {
	csrfToken := "csrf-rbac-test-token-0123456789"
	tests := []struct {
		name          string
		roles         []string
		method        string
		path          string
		body          string
		wantStatus    int
		wantLists     int
		wantPublishes int
	}{
		{
			name:          "unassigned staff cannot read authoring data",
			roles:         []string{},
			method:        http.MethodGet,
			path:          "/api/v1/staff/admin/courses",
			body:          "",
			wantStatus:    http.StatusForbidden,
			wantLists:     0,
			wantPublishes: 0,
		},
		{
			name:          "curator cannot read sensitive authoring data",
			roles:         []string{"curator"},
			method:        http.MethodGet,
			path:          "/api/v1/staff/admin/courses",
			body:          "",
			wantStatus:    http.StatusForbidden,
			wantLists:     0,
			wantPublishes: 0,
		},
		{
			name:          "administrator can read authoring data",
			roles:         []string{"administrator"},
			method:        http.MethodGet,
			path:          "/api/v1/staff/admin/courses",
			body:          "",
			wantStatus:    http.StatusOK,
			wantLists:     1,
			wantPublishes: 0,
		},
		{
			name:          "unassigned staff cannot publish",
			roles:         []string{},
			method:        http.MethodPost,
			path:          "/api/v1/staff/admin/courses/77/publish",
			body:          "{}",
			wantStatus:    http.StatusForbidden,
			wantLists:     0,
			wantPublishes: 0,
		},
		{
			name:          "curator cannot publish",
			roles:         []string{"curator"},
			method:        http.MethodPost,
			path:          "/api/v1/staff/admin/courses/77/publish",
			body:          "{}",
			wantStatus:    http.StatusForbidden,
			wantLists:     0,
			wantPublishes: 0,
		},
		{
			name:          "administrator can publish",
			roles:         []string{"administrator"},
			method:        http.MethodPost,
			path:          "/api/v1/staff/admin/courses/77/publish",
			body:          "{}",
			wantStatus:    http.StatusNoContent,
			wantLists:     0,
			wantPublishes: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			identity := domain.StaffSessionIdentity{
				StaffID: 42, Roles: tt.roles, DisplayName: "Staff", Email: "staff@example.test",
				CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
				MFAAuthenticated: true,
			}
			authAPI := &fakeStaffAuthAPI{authIdentity: identity}
			authoring := &fakeStaffAuthoringAPI{}
			handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
				fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
			)

			request := httptest.NewRequest(tt.method, "https://admin.example.test"+tt.path, strings.NewReader(tt.body))
			request.Header.Set("Origin", "https://admin.example.test")
			request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
			if tt.method != http.MethodGet {
				request.Header.Set("Content-Type", "application/json")
				request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
				request.Header.Set("X-CSRF-Token", csrfToken)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if authoring.listCoursesCalls != tt.wantLists {
				t.Fatalf("list calls = %d, want %d", authoring.listCoursesCalls, tt.wantLists)
			}
			if authoring.publishCourseCalls != tt.wantPublishes {
				t.Fatalf("publish calls = %d, want %d", authoring.publishCourseCalls, tt.wantPublishes)
			}
		})
	}
}

type fakeStaffAuthoringAPI struct {
	listCoursesCalls               int
	listCoursesResult              []domain.Course
	listCoursesErr                 error
	listLessonsCalls               int
	listLessonsCourseID            int64
	listLessonsResult              []domain.StaffLesson
	listLessonsErr                 error
	listQuestionsCalls             int
	listQuestionsVersionID         int64
	listQuestionsResult            []domain.LessonQuestion
	listQuestionsErr               error
	createCourseCalls              int
	createCourseParams             domain.CreateCourseParams
	createCourseResult             domain.Course
	createCourseErr                error
	createLessonCalls              int
	createLessonParams             domain.CreateLessonParams
	createLessonResult             domain.Lesson
	createLessonErr                error
	importLessonCalls              int
	importLessonParams             domain.ImportDraftLessonParams
	importLessonResult             domain.Lesson
	importLessonErr                error
	updateLessonVersionCalls       int
	updateLessonVersionID          int64
	updateLessonVersionTitle       string
	updateLessonVersionDescription *string
	updateLessonVersionStaffID     int64
	updateLessonVersionErr         error
	createRevisionCalls            int
	createRevisionLessonID         int64
	createRevisionStaffID          int64
	createRevisionResult           domain.Lesson
	createRevisionErr              error
	createQuestionCalls            int
	createQuestionParams           domain.CreateQuestionParams
	createQuestionResult           domain.LessonQuestion
	createQuestionErr              error
	updateQuestionCalls            int
	updateQuestionID               int64
	updateQuestionParams           domain.CreateQuestionParams
	updateQuestionStaffID          int64
	updateQuestionResult           domain.LessonQuestion
	updateQuestionErr              error
	publishVersionCalls            int
	publishVersionID               int64
	publishVersionStaffID          int64
	publishVersionErr              error
	publishCourseCalls             int
	publishCourseID                int64
	publishCourseStaffID           int64
	publishCourseErr               error
	assignRoleCalls                int
	assignRoleActorID              int64
	assignRoleTargetID             int64
	assignRoleCode                 string
	assignRoleErr                  error
	revokeRoleCalls                int
	revokeRoleActorID              int64
	revokeRoleTargetID             int64
	revokeRoleCode                 string
	revokeRoleErr                  error
}

func (f *fakeStaffAuthoringAPI) ListCoursesForStaff(_ context.Context) ([]domain.Course, error) {
	f.listCoursesCalls++
	return f.listCoursesResult, f.listCoursesErr
}

func (f *fakeStaffAuthoringAPI) ListLessonsForStaffByCourseID(_ context.Context, courseID int64) ([]domain.StaffLesson, error) {
	f.listLessonsCalls++
	f.listLessonsCourseID = courseID
	return f.listLessonsResult, f.listLessonsErr
}

func (f *fakeStaffAuthoringAPI) ListQuestionsForStaffVersion(_ context.Context, versionID int64) ([]domain.LessonQuestion, error) {
	f.listQuestionsCalls++
	f.listQuestionsVersionID = versionID
	return f.listQuestionsResult, f.listQuestionsErr
}

func (f *fakeStaffAuthoringAPI) CreateDraftCourse(_ context.Context, params domain.CreateCourseParams) (domain.Course, error) {
	f.createCourseCalls++
	f.createCourseParams = params
	return f.createCourseResult, f.createCourseErr
}

func (f *fakeStaffAuthoringAPI) CreateDraftLesson(_ context.Context, params domain.CreateLessonParams) (domain.Lesson, error) {
	f.createLessonCalls++
	f.createLessonParams = params
	return f.createLessonResult, f.createLessonErr
}

func (f *fakeStaffAuthoringAPI) ImportDraftLesson(_ context.Context, params domain.ImportDraftLessonParams) (domain.Lesson, error) {
	f.importLessonCalls++
	f.importLessonParams = params
	return f.importLessonResult, f.importLessonErr
}

func (f *fakeStaffAuthoringAPI) UpdateDraftLessonVersion(_ context.Context, versionID int64, title string, description *string, staffID int64) error {
	f.updateLessonVersionCalls++
	f.updateLessonVersionID = versionID
	f.updateLessonVersionTitle = title
	f.updateLessonVersionDescription = description
	f.updateLessonVersionStaffID = staffID
	return f.updateLessonVersionErr
}

func (f *fakeStaffAuthoringAPI) CreateDraftRevision(_ context.Context, lessonID, staffID int64) (domain.Lesson, error) {
	f.createRevisionCalls++
	f.createRevisionLessonID = lessonID
	f.createRevisionStaffID = staffID
	return f.createRevisionResult, f.createRevisionErr
}

func (f *fakeStaffAuthoringAPI) CreateQuestion(_ context.Context, params domain.CreateQuestionParams) (domain.LessonQuestion, error) {
	f.createQuestionCalls++
	f.createQuestionParams = params
	return f.createQuestionResult, f.createQuestionErr
}

func (f *fakeStaffAuthoringAPI) UpdateQuestion(_ context.Context, questionID int64, params domain.CreateQuestionParams, staffID int64) (domain.LessonQuestion, error) {
	f.updateQuestionCalls++
	f.updateQuestionID = questionID
	f.updateQuestionParams = params
	f.updateQuestionStaffID = staffID
	return f.updateQuestionResult, f.updateQuestionErr
}

func (f *fakeStaffAuthoringAPI) PublishLessonVersion(_ context.Context, versionID, staffID int64) error {
	f.publishVersionCalls++
	f.publishVersionID = versionID
	f.publishVersionStaffID = staffID
	return f.publishVersionErr
}

func (f *fakeStaffAuthoringAPI) PublishCourse(_ context.Context, courseID, staffID int64) error {
	f.publishCourseCalls++
	f.publishCourseID = courseID
	f.publishCourseStaffID = staffID
	return f.publishCourseErr
}

func (f *fakeStaffAuthoringAPI) AssignStaffRole(_ context.Context, actorID, targetID int64, roleCode string) error {
	f.assignRoleCalls++
	f.assignRoleActorID, f.assignRoleTargetID, f.assignRoleCode = actorID, targetID, roleCode
	return f.assignRoleErr
}

func (f *fakeStaffAuthoringAPI) RevokeStaffRole(_ context.Context, actorID, targetID int64, roleCode string) error {
	f.revokeRoleCalls++
	f.revokeRoleActorID, f.revokeRoleTargetID, f.revokeRoleCode = actorID, targetID, roleCode
	return f.revokeRoleErr
}

func TestStaffCreateDraftCourseUsesAuthenticatedActorAndCSRF(t *testing.T) {
	csrfToken := "csrf-test-token-0123456789"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	createdAt := time.Now().UTC()
	authoring := &fakeStaffAuthoringAPI{createCourseResult: domain.Course{
		ID: 99, Slug: "new-course", Title: "New course", Status: "draft",
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	makeRequest := func(includeCSRF bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/admin/courses",
			strings.NewReader(`{"slug":"new-course","title":"New course","description":"Draft description"}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		if includeCSRF {
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	withoutCSRF := makeRequest(false)
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("request without CSRF status = %d, want %d; body=%s", withoutCSRF.Code, http.StatusForbidden, withoutCSRF.Body.String())
	}
	if authoring.createCourseCalls != 0 {
		t.Fatal("authoring service was called without a valid CSRF token")
	}

	response := makeRequest(true)
	if response.Code != http.StatusCreated {
		t.Fatalf("valid request status = %d, want %d; body=%s", response.Code, http.StatusCreated, response.Body.String())
	}
	if authoring.createCourseCalls != 1 {
		t.Fatalf("create course calls = %d, want 1", authoring.createCourseCalls)
	}
	if authoring.createCourseParams.CreatedByStaffID != identity.StaffID {
		t.Fatalf("CreatedByStaffID = %d, want authenticated staff ID %d", authoring.createCourseParams.CreatedByStaffID, identity.StaffID)
	}
	if strings.Contains(response.Body.String(), csrfToken) || strings.Contains(response.Body.String(), "staff_session") {
		t.Fatal("course creation response leaked authentication material")
	}
}

func TestStaffCreateDraftLessonUsesAuthenticatedActorAndCoursePath(t *testing.T) {
	csrfToken := "csrf-lesson-test-token-0123456789"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{createLessonResult: domain.Lesson{
		ID: 123, CourseID: 77, CourseTitle: "Draft course", Position: 1,
		LessonVersionID: 124, VersionNumber: 1, Title: "First lesson",
	}}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	makeRequest := func(body string, includeCSRF bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/admin/courses/77/lessons",
			strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		if includeCSRF {
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	withoutCSRF := makeRequest(`{"title":"First lesson"}`, false)
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("request without CSRF status = %d, want %d; body=%s", withoutCSRF.Code, http.StatusForbidden, withoutCSRF.Body.String())
	}
	if authoring.createLessonCalls != 0 {
		t.Fatal("authoring service was called without a valid CSRF token")
	}

	withUntrustedCourseID := makeRequest(`{"title":"First lesson","course_id":999}`, true)
	if withUntrustedCourseID.Code != http.StatusBadRequest {
		t.Fatalf("request with caller-supplied course_id status = %d, want %d; body=%s", withUntrustedCourseID.Code, http.StatusBadRequest, withUntrustedCourseID.Body.String())
	}
	if authoring.createLessonCalls != 0 {
		t.Fatal("request with unknown course_id field reached the authoring service")
	}

	response := makeRequest(`{"title":"First lesson","description":"Draft description"}`, true)
	if response.Code != http.StatusCreated {
		t.Fatalf("valid request status = %d, want %d; body=%s", response.Code, http.StatusCreated, response.Body.String())
	}
	if authoring.createLessonCalls != 1 {
		t.Fatalf("create lesson calls = %d, want 1", authoring.createLessonCalls)
	}
	if authoring.createLessonParams.CourseID != 77 {
		t.Fatalf("CourseID = %d, want path course ID 77", authoring.createLessonParams.CourseID)
	}
	if authoring.createLessonParams.CreatedByStaffID != identity.StaffID {
		t.Fatalf("CreatedByStaffID = %d, want authenticated staff ID %d", authoring.createLessonParams.CreatedByStaffID, identity.StaffID)
	}
	if strings.Contains(response.Body.String(), csrfToken) || strings.Contains(response.Body.String(), "staff_session") {
		t.Fatal("lesson creation response leaked authentication material")
	}
}

func TestStaffUpdateDraftLessonVersionRequiresSessionAndCSRF(t *testing.T) {
	csrfToken := "csrf-lesson-update-test-token-012345"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)
	body := `{"title":"Updated lesson","description":"Updated description"}`
	makeRequest := func(versionID, payload string, includeCSRF bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPut,
			"https://admin.example.test/api/v1/staff/admin/lesson-versions/"+versionID,
			strings.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		if includeCSRF {
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	unauthenticated := httptest.NewRequest(http.MethodPut,
		"https://admin.example.test/api/v1/staff/admin/lesson-versions/77", strings.NewReader(body))
	unauthenticated.Header.Set("Content-Type", "application/json")
	unauthenticated.Header.Set("Origin", "https://admin.example.test")
	unauthenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d; body=%s",
			unauthenticatedResponse.Code, http.StatusUnauthorized, unauthenticatedResponse.Body.String())
	}
	if authoring.updateLessonVersionCalls != 0 {
		t.Fatal("lesson version update reached the service without a staff session")
	}

	withoutCSRF := makeRequest("77", body, false)
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("request without CSRF status = %d, want %d; body=%s",
			withoutCSRF.Code, http.StatusForbidden, withoutCSRF.Body.String())
	}
	if authoring.updateLessonVersionCalls != 0 {
		t.Fatal("lesson version update reached the service without a valid CSRF token")
	}

	withUntrustedActor := makeRequest("77",
		`{"title":"Updated lesson","description":"Updated description","updated_by_staff_id":999}`, true)
	if withUntrustedActor.Code != http.StatusBadRequest {
		t.Fatalf("request with caller-supplied actor ID status = %d, want %d; body=%s",
			withUntrustedActor.Code, http.StatusBadRequest, withUntrustedActor.Body.String())
	}
	if authoring.updateLessonVersionCalls != 0 {
		t.Fatal("caller-supplied actor ID reached the lesson version update service")
	}

	badID := makeRequest("0", body, true)
	if badID.Code != http.StatusBadRequest {
		t.Fatalf("zero version ID status = %d, want %d; body=%s",
			badID.Code, http.StatusBadRequest, badID.Body.String())
	}
	if authoring.updateLessonVersionCalls != 0 {
		t.Fatal("invalid version ID reached the lesson version update service")
	}

	response := makeRequest("77", body, true)
	if response.Code != http.StatusNoContent {
		t.Fatalf("valid request status = %d, want %d; body=%s",
			response.Code, http.StatusNoContent, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if authoring.updateLessonVersionCalls != 1 ||
		authoring.updateLessonVersionID != 77 ||
		authoring.updateLessonVersionTitle != "Updated lesson" ||
		authoring.updateLessonVersionDescription == nil ||
		*authoring.updateLessonVersionDescription != "Updated description" ||
		authoring.updateLessonVersionStaffID != identity.StaffID {
		t.Fatalf("unexpected lesson version update call: calls=%d version=%d title=%q description=%v actor=%d",
			authoring.updateLessonVersionCalls, authoring.updateLessonVersionID,
			authoring.updateLessonVersionTitle, authoring.updateLessonVersionDescription,
			authoring.updateLessonVersionStaffID)
	}
}

func TestStaffCreateQuestionUsesAuthenticatedActorAndVersionPath(t *testing.T) {
	csrfToken := "csrf-question-test-token-0123456789"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	createdAt := time.Now().UTC()
	authoring := &fakeStaffAuthoringAPI{createQuestionResult: domain.LessonQuestion{
		ID: 301, LessonVersionID: 124, QuestionNumber: 1, Prompt: "Question text",
		ExpectedAnswer: "Internal expected answer", AnswerType: "text", CreatedAt: createdAt, UpdatedAt: createdAt,
	}}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	makeRequest := func(body string, includeCSRF bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/admin/lesson-versions/124/questions",
			strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		if includeCSRF {
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	payload := `{"question_number":1,"prompt":"Question text","expected_answer":"Internal expected answer","answer_type":"text"}`
	withoutCSRF := makeRequest(payload, false)
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("request without CSRF status = %d, want %d; body=%s", withoutCSRF.Code, http.StatusForbidden, withoutCSRF.Body.String())
	}
	if authoring.createQuestionCalls != 0 {
		t.Fatal("authoring service was called without a valid CSRF token")
	}

	withUntrustedVersionID := makeRequest(`{"lesson_version_id":999,"question_number":1,"prompt":"Question text","expected_answer":"Answer","answer_type":"text"}`, true)
	if withUntrustedVersionID.Code != http.StatusBadRequest {
		t.Fatalf("request with caller-supplied lesson_version_id status = %d, want %d; body=%s", withUntrustedVersionID.Code, http.StatusBadRequest, withUntrustedVersionID.Body.String())
	}
	if authoring.createQuestionCalls != 0 {
		t.Fatal("request with caller-supplied lesson_version_id reached the authoring service")
	}

	response := makeRequest(payload, true)
	if response.Code != http.StatusCreated {
		t.Fatalf("valid request status = %d, want %d; body=%s", response.Code, http.StatusCreated, response.Body.String())
	}
	if authoring.createQuestionCalls != 1 {
		t.Fatalf("create question calls = %d, want 1", authoring.createQuestionCalls)
	}
	params := authoring.createQuestionParams
	if params.LessonVersionID != 124 {
		t.Fatalf("LessonVersionID = %d, want path version ID 124", params.LessonVersionID)
	}
	if params.CreatedByStaffID != identity.StaffID {
		t.Fatalf("CreatedByStaffID = %d, want authenticated staff ID %d", params.CreatedByStaffID, identity.StaffID)
	}
	if strings.Contains(response.Body.String(), "Internal expected answer") || strings.Contains(response.Body.String(), csrfToken) ||
		strings.Contains(response.Body.String(), "staff_session") {
		t.Fatal("question creation response leaked internal answer or authentication material")
	}
}

func TestStaffListLessonsForCourseRequiresSessionAndReturnsLatestVersionMetadata(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		ExpiresAt:        time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{listLessonsResult: []domain.StaffLesson{{
		ID: 91, CourseID: 77, CourseTitle: "Draft course", Position: 1,
		LessonVersionID: 93, VersionNumber: 2, VersionStatus: "draft",
		Title: "Lesson under revision", QuestionCount: 3,
	}}}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	unauthenticated := httptest.NewRequest(http.MethodGet,
		"https://admin.example.test/api/v1/staff/admin/courses/77/lessons", nil)
	unauthenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d; body=%s",
			unauthenticatedResponse.Code, http.StatusUnauthorized, unauthenticatedResponse.Body.String())
	}
	if authoring.listLessonsCalls != 0 {
		t.Fatal("authoring service was called without a staff session")
	}

	request := httptest.NewRequest(http.MethodGet,
		"https://admin.example.test/api/v1/staff/admin/courses/77/lessons", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("valid session status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if authoring.listLessonsCalls != 1 || authoring.listLessonsCourseID != 77 {
		t.Fatalf("list lessons calls/course ID = %d/%d, want 1/77",
			authoring.listLessonsCalls, authoring.listLessonsCourseID)
	}
	var body struct {
		Lessons []domain.StaffLesson `json:"lessons"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode lessons response: %v", err)
	}
	if len(body.Lessons) != 1 {
		t.Fatalf("lessons count = %d, want 1", len(body.Lessons))
	}
	lesson := body.Lessons[0]
	if lesson.ID != 91 || lesson.LessonVersionID != 93 || lesson.VersionNumber != 2 ||
		lesson.VersionStatus != "draft" || lesson.QuestionCount != 3 {
		t.Fatalf("staff lesson metadata is incomplete: %+v", lesson)
	}
	for _, forbidden := range []string{"expected_answer", "expected_explanation", "staff_session"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("staff lesson listing leaked forbidden field/material %q: %s", forbidden, response.Body.String())
		}
	}

	badID := httptest.NewRequest(http.MethodGet,
		"https://admin.example.test/api/v1/staff/admin/courses/0/lessons", nil)
	badID.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	badIDResponse := httptest.NewRecorder()
	handler.ServeHTTP(badIDResponse, badID)
	if badIDResponse.Code != http.StatusBadRequest {
		t.Fatalf("zero course ID status = %d, want %d; body=%s",
			badIDResponse.Code, http.StatusBadRequest, badIDResponse.Body.String())
	}
	if authoring.listLessonsCalls != 1 {
		t.Fatal("invalid course ID reached the authoring service")
	}
}

func TestStaffListQuestionsForVersionRequiresSessionAndReturnsInternalAuthoringData(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		ExpiresAt:        time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	explanation := "Internal explanation"
	authoring := &fakeStaffAuthoringAPI{listQuestionsResult: []domain.LessonQuestion{{
		ID: 501, LessonVersionID: 93, QuestionNumber: 1, Prompt: "Question text",
		ExpectedAnswer: "Internal expected answer", AnswerType: "single_choice",
		ExpectedExplanation: &explanation,
		Criteria:            []domain.QuestionCriterion{{Key: "core", Description: "Core concept", Weight: 2, Required: true}},
		Options:             []domain.QuestionOption{{ID: 601, Key: "A", Text: "Correct option", IsCorrect: true}, {ID: 602, Key: "B", Text: "Other option"}},
		CommonMistakes:      []domain.CommonMistake{{Text: "Mistake", Explanation: "How to correct it"}},
		BiblePassages:       []domain.BiblePassage{{ID: 701, BookName: "John", Chapter: 3, StartVerse: 16, EndVerse: 17, PassageText: &explanation, SourceNote: &explanation}},
	}}}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	unauthenticated := httptest.NewRequest(http.MethodGet,
		"https://admin.example.test/api/v1/staff/admin/lesson-versions/93/questions", nil)
	unauthenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d; body=%s", unauthenticatedResponse.Code, http.StatusUnauthorized, unauthenticatedResponse.Body.String())
	}
	if authoring.listQuestionsCalls != 0 {
		t.Fatal("authoring service was called without a staff session")
	}

	request := httptest.NewRequest(http.MethodGet,
		"https://admin.example.test/api/v1/staff/admin/lesson-versions/93/questions", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("valid session status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if authoring.listQuestionsCalls != 1 || authoring.listQuestionsVersionID != 93 {
		t.Fatalf("list questions calls/version ID = %d/%d, want 1/93", authoring.listQuestionsCalls, authoring.listQuestionsVersionID)
	}
	for _, expected := range []string{`"expected_answer":"Internal expected answer"`, `"expected_explanation":"Internal explanation"`, `"is_correct":true`, `"criteria"`, `"common_mistakes"`, `"bible_passages"`} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("staff response does not include %q: %s", expected, response.Body.String())
		}
	}
	if strings.Contains(response.Body.String(), "staff_session") {
		t.Fatal("staff questions response leaked a session cookie name")
	}

	badID := httptest.NewRequest(http.MethodGet,
		"https://admin.example.test/api/v1/staff/admin/lesson-versions/0/questions", nil)
	badID.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	badIDResponse := httptest.NewRecorder()
	handler.ServeHTTP(badIDResponse, badID)
	if badIDResponse.Code != http.StatusBadRequest {
		t.Fatalf("zero version ID status = %d, want %d; body=%s", badIDResponse.Code, http.StatusBadRequest, badIDResponse.Body.String())
	}
	if authoring.listQuestionsCalls != 1 {
		t.Fatal("invalid version ID reached the authoring service")
	}
}

func TestStaffCreateDraftRevisionUsesAuthenticatedActorAndCSRF(t *testing.T) {
	csrfToken := "csrf-revision-test-token-0123456789"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{createRevisionResult: domain.Lesson{
		ID: 77, CourseID: 88, CourseTitle: "Published course", Position: 1,
		LessonVersionID: 99, VersionNumber: 2, Title: "Lesson in revision", QuestionCount: 4,
	}}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	makeRequest := func(pathID, body string, includeCSRF bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost,
			"https://admin.example.test/api/v1/staff/admin/lessons/"+pathID+"/revisions",
			strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		if includeCSRF {
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	unauthenticated := httptest.NewRequest(http.MethodPost,
		"https://admin.example.test/api/v1/staff/admin/lessons/77/revisions",
		strings.NewReader(`{}`))
	unauthenticated.Header.Set("Content-Type", "application/json")
	unauthenticated.Header.Set("Origin", "https://admin.example.test")
	unauthenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d; body=%s",
			unauthenticatedResponse.Code, http.StatusUnauthorized, unauthenticatedResponse.Body.String())
	}
	if authoring.createRevisionCalls != 0 {
		t.Fatal("revision creation service was called without a staff session")
	}

	withoutCSRF := makeRequest("77", `{}`, false)
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("request without CSRF status = %d, want %d; body=%s",
			withoutCSRF.Code, http.StatusForbidden, withoutCSRF.Body.String())
	}
	if authoring.createRevisionCalls != 0 {
		t.Fatal("revision creation service was called without a valid CSRF token")
	}

	withUntrustedActor := makeRequest("77", `{"created_by_staff_id":999}`, true)
	if withUntrustedActor.Code != http.StatusBadRequest {
		t.Fatalf("request with caller-supplied actor ID status = %d, want %d; body=%s",
			withUntrustedActor.Code, http.StatusBadRequest, withUntrustedActor.Body.String())
	}
	if authoring.createRevisionCalls != 0 {
		t.Fatal("request with caller-supplied actor reached the authoring service")
	}

	response := makeRequest("77", `{}`, true)
	if response.Code != http.StatusCreated {
		t.Fatalf("valid request status = %d, want %d; body=%s",
			response.Code, http.StatusCreated, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if authoring.createRevisionCalls != 1 || authoring.createRevisionLessonID != 77 ||
		authoring.createRevisionStaffID != identity.StaffID {
		t.Fatalf("revision service calls/lesson/staff = %d/%d/%d, want 1/77/%d",
			authoring.createRevisionCalls, authoring.createRevisionLessonID,
			authoring.createRevisionStaffID, identity.StaffID)
	}
	if !strings.Contains(response.Body.String(), `"version_status":"draft"`) ||
		!strings.Contains(response.Body.String(), `"lesson_version_id":99`) ||
		!strings.Contains(response.Body.String(), `"question_count":4`) {
		t.Fatalf("revision response is missing metadata: %s", response.Body.String())
	}
	if strings.Contains(response.Body.String(), csrfToken) || strings.Contains(response.Body.String(), "staff_session") ||
		strings.Contains(response.Body.String(), "expected_answer") {
		t.Fatal("revision response leaked authentication material or internal question answers")
	}

	badID := makeRequest("0", `{}`, true)
	if badID.Code != http.StatusBadRequest {
		t.Fatalf("zero lesson ID status = %d, want %d; body=%s",
			badID.Code, http.StatusBadRequest, badID.Body.String())
	}
	if authoring.createRevisionCalls != 1 {
		t.Fatal("invalid lesson ID reached the authoring service")
	}
}

func TestStaffPublishLessonVersionRequiresSessionAndCSRF(t *testing.T) {
	csrfToken := "csrf-publish-test-token-0123456789"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	makeRequest := func(pathID, body string, includeCSRF bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost,
			"https://admin.example.test/api/v1/staff/admin/lesson-versions/"+pathID+"/publish",
			strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		if includeCSRF {
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	unauthenticated := httptest.NewRequest(http.MethodPost,
		"https://admin.example.test/api/v1/staff/admin/lesson-versions/77/publish", strings.NewReader("{}"))
	unauthenticated.Header.Set("Content-Type", "application/json")
	unauthenticated.Header.Set("Origin", "https://admin.example.test")
	unauthenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d; body=%s",
			unauthenticatedResponse.Code, http.StatusUnauthorized, unauthenticatedResponse.Body.String())
	}
	if authoring.publishVersionCalls != 0 {
		t.Fatal("publication service was called without a staff session")
	}

	withoutCSRF := makeRequest("77", "{}", false)
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("request without CSRF status = %d, want %d; body=%s",
			withoutCSRF.Code, http.StatusForbidden, withoutCSRF.Body.String())
	}
	if authoring.publishVersionCalls != 0 {
		t.Fatal("publication service was called without a valid CSRF token")
	}

	withUntrustedActor := makeRequest("77", `{"published_by_staff_id":999}`, true)
	if withUntrustedActor.Code != http.StatusBadRequest {
		t.Fatalf("request with caller-supplied actor ID status = %d, want %d; body=%s",
			withUntrustedActor.Code, http.StatusBadRequest, withUntrustedActor.Body.String())
	}
	if authoring.publishVersionCalls != 0 {
		t.Fatal("caller-supplied actor reached the publication service")
	}

	response := makeRequest("77", "{}", true)
	if response.Code != http.StatusNoContent {
		t.Fatalf("valid request status = %d, want %d; body=%s",
			response.Code, http.StatusNoContent, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if authoring.publishVersionCalls != 1 || authoring.publishVersionID != 77 ||
		authoring.publishVersionStaffID != identity.StaffID {
		t.Fatalf("publication calls/version/staff = %d/%d/%d, want 1/77/%d",
			authoring.publishVersionCalls, authoring.publishVersionID,
			authoring.publishVersionStaffID, identity.StaffID)
	}

	badID := makeRequest("0", "{}", true)
	if badID.Code != http.StatusBadRequest {
		t.Fatalf("zero version ID status = %d, want %d; body=%s",
			badID.Code, http.StatusBadRequest, badID.Body.String())
	}
	if authoring.publishVersionCalls != 1 {
		t.Fatal("invalid version ID reached the publication service")
	}
}

func TestStaffPublishCourseRequiresSessionAndCSRF(t *testing.T) {
	csrfToken := "csrf-course-publish-test-token-012345"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	makeRequest := func(pathID, body string, includeCSRF bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost,
			"https://admin.example.test/api/v1/staff/admin/courses/"+pathID+"/publish",
			strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		if includeCSRF {
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	unauthenticated := httptest.NewRequest(http.MethodPost,
		"https://admin.example.test/api/v1/staff/admin/courses/77/publish", strings.NewReader("{}"))
	unauthenticated.Header.Set("Content-Type", "application/json")
	unauthenticated.Header.Set("Origin", "https://admin.example.test")
	unauthenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d; body=%s",
			unauthenticatedResponse.Code, http.StatusUnauthorized, unauthenticatedResponse.Body.String())
	}
	if authoring.publishCourseCalls != 0 {
		t.Fatal("course publication service was called without a staff session")
	}

	withoutCSRF := makeRequest("77", "{}", false)
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("request without CSRF status = %d, want %d; body=%s",
			withoutCSRF.Code, http.StatusForbidden, withoutCSRF.Body.String())
	}
	if authoring.publishCourseCalls != 0 {
		t.Fatal("course publication service was called without a valid CSRF token")
	}

	withUntrustedActor := makeRequest("77", `{"published_by_staff_id":999}`, true)
	if withUntrustedActor.Code != http.StatusBadRequest {
		t.Fatalf("request with caller-supplied actor ID status = %d, want %d; body=%s",
			withUntrustedActor.Code, http.StatusBadRequest, withUntrustedActor.Body.String())
	}
	if authoring.publishCourseCalls != 0 {
		t.Fatal("caller-supplied actor reached the course publication service")
	}

	response := makeRequest("77", "{}", true)
	if response.Code != http.StatusNoContent {
		t.Fatalf("valid request status = %d, want %d; body=%s",
			response.Code, http.StatusNoContent, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if authoring.publishCourseCalls != 1 || authoring.publishCourseID != 77 ||
		authoring.publishCourseStaffID != identity.StaffID {
		t.Fatalf("course publication calls/course/staff = %d/%d/%d, want 1/77/%d",
			authoring.publishCourseCalls, authoring.publishCourseID,
			authoring.publishCourseStaffID, identity.StaffID)
	}

	badID := makeRequest("0", "{}", true)
	if badID.Code != http.StatusBadRequest {
		t.Fatalf("zero course ID status = %d, want %d; body=%s",
			badID.Code, http.StatusBadRequest, badID.Body.String())
	}
	if authoring.publishCourseCalls != 1 {
		t.Fatal("invalid course ID reached the publication service")
	}
}

func TestStaffUpdateQuestionRequiresSessionAndCSRF(t *testing.T) {
	csrfToken := "csrf-question-update-test-token-012345"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	updatedAt := time.Now().UTC()
	authoring := &fakeStaffAuthoringAPI{updateQuestionResult: domain.LessonQuestion{
		ID: 77, LessonVersionID: 93, QuestionNumber: 2, AnswerType: "text", UpdatedAt: updatedAt,
	}}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	body := `{
		"question_number": 2,
		"prompt": "Updated prompt",
		"expected_answer": "Updated expected answer",
		"answer_type": "text",
		"expected_explanation": "Updated explanation",
		"criteria": [],
		"options": [],
		"common_mistakes": [],
		"bible_passages": []
	}`
	makeRequest := func(versionID, questionID, payload string, includeCSRF bool) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPut,
			"https://admin.example.test/api/v1/staff/admin/lesson-versions/"+versionID+"/questions/"+questionID,
			strings.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		if includeCSRF {
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	unauthenticated := httptest.NewRequest(http.MethodPut,
		"https://admin.example.test/api/v1/staff/admin/lesson-versions/93/questions/77",
		strings.NewReader(body))
	unauthenticated.Header.Set("Content-Type", "application/json")
	unauthenticated.Header.Set("Origin", "https://admin.example.test")
	unauthenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d; body=%s",
			unauthenticatedResponse.Code, http.StatusUnauthorized, unauthenticatedResponse.Body.String())
	}
	if authoring.updateQuestionCalls != 0 {
		t.Fatal("question update service was called without a staff session")
	}

	withoutCSRF := makeRequest("93", "77", body, false)
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("request without CSRF status = %d, want %d; body=%s",
			withoutCSRF.Code, http.StatusForbidden, withoutCSRF.Body.String())
	}
	if authoring.updateQuestionCalls != 0 {
		t.Fatal("question update service was called without a valid CSRF token")
	}

	withUntrustedActor := makeRequest("93", "77", strings.TrimSuffix(body, "}")+`, "updated_by_staff_id": 999}`, true)
	if withUntrustedActor.Code != http.StatusBadRequest {
		t.Fatalf("request with caller-supplied actor ID status = %d, want %d; body=%s",
			withUntrustedActor.Code, http.StatusBadRequest, withUntrustedActor.Body.String())
	}
	if authoring.updateQuestionCalls != 0 {
		t.Fatal("caller-supplied actor reached the question update service")
	}

	response := makeRequest("93", "77", body, true)
	if response.Code != http.StatusOK {
		t.Fatalf("valid request status = %d, want %d; body=%s",
			response.Code, http.StatusOK, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if authoring.updateQuestionCalls != 1 || authoring.updateQuestionID != 77 ||
		authoring.updateQuestionStaffID != identity.StaffID ||
		authoring.updateQuestionParams.LessonVersionID != 93 ||
		authoring.updateQuestionParams.QuestionNumber != 2 ||
		authoring.updateQuestionParams.Prompt != "Updated prompt" {
		t.Fatalf("update call/ids/staff/payload = %d/%d/%d/%d/%d/%q",
			authoring.updateQuestionCalls, authoring.updateQuestionID,
			authoring.updateQuestionStaffID, authoring.updateQuestionParams.LessonVersionID,
			authoring.updateQuestionParams.QuestionNumber, authoring.updateQuestionParams.Prompt)
	}
	if strings.Contains(response.Body.String(), "Updated expected answer") ||
		strings.Contains(response.Body.String(), csrfToken) ||
		strings.Contains(response.Body.String(), "staff_session") {
		t.Fatal("question update response leaked internal answer or authentication material")
	}

	badVersionID := makeRequest("0", "77", body, true)
	if badVersionID.Code != http.StatusBadRequest {
		t.Fatalf("zero version ID status = %d, want %d; body=%s",
			badVersionID.Code, http.StatusBadRequest, badVersionID.Body.String())
	}
	badQuestionID := makeRequest("93", "0", body, true)
	if badQuestionID.Code != http.StatusBadRequest {
		t.Fatalf("zero question ID status = %d, want %d; body=%s",
			badQuestionID.Code, http.StatusBadRequest, badQuestionID.Body.String())
	}
	if authoring.updateQuestionCalls != 1 {
		t.Fatal("invalid path ID reached the question update service")
	}
}

func TestStaffRoleManagementRequiresAdministratorAndUsesSessionActor(t *testing.T) {
	csrfToken := "csrf-role-management-token-0123456789"
	makeHandler := func(roles []string) (*fakeStaffAuthoringAPI, http.Handler) {
		identity := domain.StaffSessionIdentity{
			StaffID: 42, Roles: roles, DisplayName: "Staff", Email: "staff@example.test",
			CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
			MFAAuthenticated: true,
		}
		authAPI := &fakeStaffAuthAPI{authIdentity: identity}
		authoring := &fakeStaffAuthoringAPI{}
		handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
			fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
		)
		return authoring, handler
	}
	makeRequest := func(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "https://admin.example.test"+path, strings.NewReader(body))
		request.Header.Set("Origin", "https://admin.example.test")
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
		request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
		request.Header.Set("X-CSRF-Token", csrfToken)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	t.Run("administrator grants role with authenticated actor", func(t *testing.T) {
		authoring, handler := makeHandler([]string{"administrator"})
		response := makeRequest(handler, http.MethodPost, "/api/v1/staff/admin/staff/55/roles", `{"role_code":"curator"}`)
		if response.Code != http.StatusCreated {
			t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusCreated, response.Body.String())
		}
		if authoring.assignRoleCalls != 1 || authoring.assignRoleActorID != 42 ||
			authoring.assignRoleTargetID != 55 || authoring.assignRoleCode != "curator" {
			t.Fatalf("unexpected role assignment call: %+v", authoring)
		}
	})
	t.Run("caller cannot supply actor ID", func(t *testing.T) {
		authoring, handler := makeHandler([]string{"administrator"})
		response := makeRequest(handler, http.MethodPost, "/api/v1/staff/admin/staff/55/roles", `{"role_code":"curator","actor_staff_id":999}`)
		if response.Code != http.StatusBadRequest || authoring.assignRoleCalls != 0 {
			t.Fatalf("status/calls = %d/%d, want 400/0; body=%s", response.Code, authoring.assignRoleCalls, response.Body.String())
		}
	})
	t.Run("curator cannot grant roles", func(t *testing.T) {
		authoring, handler := makeHandler([]string{"curator"})
		response := makeRequest(handler, http.MethodPost, "/api/v1/staff/admin/staff/55/roles", `{"role_code":"curator"}`)
		if response.Code != http.StatusForbidden || authoring.assignRoleCalls != 0 {
			t.Fatalf("status/calls = %d/%d, want 403/0", response.Code, authoring.assignRoleCalls)
		}
	})
	t.Run("self grant is rejected", func(t *testing.T) {
		authoring, handler := makeHandler([]string{"administrator"})
		response := makeRequest(handler, http.MethodPost, "/api/v1/staff/admin/staff/42/roles", `{"role_code":"curator"}`)
		if response.Code != http.StatusBadRequest || authoring.assignRoleCalls != 0 {
			t.Fatalf("status/calls = %d/%d, want 400/0", response.Code, authoring.assignRoleCalls)
		}
	})
	t.Run("administrator revokes role", func(t *testing.T) {
		authoring, handler := makeHandler([]string{"administrator"})
		response := makeRequest(handler, http.MethodDelete, "/api/v1/staff/admin/staff/55/roles/curator", "")
		if response.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusNoContent, response.Body.String())
		}
		if authoring.revokeRoleCalls != 1 || authoring.revokeRoleActorID != 42 ||
			authoring.revokeRoleTargetID != 55 || authoring.revokeRoleCode != "curator" {
			t.Fatalf("unexpected role revocation call: %+v", authoring)
		}
	})
}
func TestStaffListQuestionsForVersionRejectsCurator(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"curator"}, DisplayName: "Curator", Email: "curator@example.test",
		ExpiresAt:        time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	request := httptest.NewRequest(http.MethodGet,
		"https://admin.example.test/api/v1/staff/admin/lesson-versions/93/questions", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("curator status = %d, want %d; body=%s", response.Code, http.StatusForbidden, response.Body.String())
	}
	if authoring.listQuestionsCalls != 0 {
		t.Fatal("curator request reached the internal authoring service")
	}
}

type unavailableStaffLoginLimiter struct{}

func (unavailableStaffLoginLimiter) Begin(context.Context, string, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return nil, 0, false, errors.New("Redis unavailable")
}

func (unavailableStaffLoginLimiter) Ping(context.Context) error {
	return errors.New("Redis unavailable")
}

func TestStaffMFAVerificationFailsClosedBeforeCheckingCodeWhenLimiterUnavailable(t *testing.T) {
	api := &fakeStaffMFAAuthAPI{
		fakeStaffAuthAPI: &fakeStaffAuthAPI{},
		verifyErr:        service.ErrInvalidMFACode,
	}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(
		fakePinger{}, testLogger(), nil, api, unavailableStaffLoginLimiter{}, true,
	)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","code":"000000"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", recorder.Code, recorder.Body.String())
	}
	if api.verifyCalls != 0 {
		t.Fatalf("VerifyMFA calls = %d, want 0 when Redis limiter is unavailable", api.verifyCalls)
	}
}

func TestStaffMFAVerificationIsRateLimitedAfterDistributedFailuresBeforeCodeCheck(t *testing.T) {
	limiter := newStaffLoginLimiter()
	const challenge = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, _, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("distributed-mfa-source-%d", attempt+1), "admin@example.test",
		)
		if !allowed {
			t.Fatalf("distributed MFA precondition %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}

	api := &fakeStaffMFAAuthAPI{
		fakeStaffAuthAPI: &fakeStaffAuthAPI{},
		verifyResult: service.StaffLoginResult{
			StaffID: 7, Email: "admin@example.test", DisplayName: "Admin",
			SessionToken: "mfa-session-token", CSRFToken: "mfa-csrf-token",
			ExpiresAt: time.Now().Add(time.Hour),
		},
	}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, limiter, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB","code":"123456"}`))
	request.RemoteAddr = "198.51.100.77:1234"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("valid MFA after distributed failures status = %d, want 429; body=%s",
			recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"error":"rate_limited"`) {
		t.Fatalf("rate-limited response missing: %s", recorder.Body.String())
	}
	if api.verifyCalls != 0 {
		t.Fatalf("VerifyMFA calls = %d, want 0 after global block", api.verifyCalls)
	}
	if len(recorder.Result().Cookies()) != 0 {
		t.Fatal("rate-limited MFA request issued session cookies")
	}
}

func TestStaffMFAVerificationCountsWrongCodesAgainstLoginLimiter(t *testing.T) {
	base := &fakeStaffAuthAPI{}
	api := &fakeStaffMFAAuthAPI{
		fakeStaffAuthAPI: base,
		verifyResult:     service.StaffLoginResult{StaffID: 7, Email: "admin@example.test"},
		verifyErr:        service.ErrInvalidMFACode,
	}
	limiter := newStaffLoginLimiter()
	handler := NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, limiter, true)

	for attempt := 1; attempt <= staffLoginAccountFailureLimit; attempt++ {
		request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
			strings.NewReader(`{"challenge_token":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","code":"000000"}`))
		request.RemoteAddr = "192.0.2.77:1234"
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("wrong-code attempt %d status = %d, want 401; body=%s",
				attempt, recorder.Code, recorder.Body.String())
		}
	}
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","code":"000000"}`))
	request.RemoteAddr = "192.0.2.77:1234"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth wrong-code attempt status = %d, want 429; body=%s",
			recorder.Code, recorder.Body.String())
	}
	if api.verifyCalls != staffLoginAccountFailureLimit {
		t.Fatalf("VerifyMFA calls = %d, want %d; blocked request must not reach MFA verification",
			api.verifyCalls, staffLoginAccountFailureLimit)
	}
}

func TestSuccessfulStaffMFAResetsAccountLoginFailures(t *testing.T) {
	base := &fakeStaffAuthAPI{}
	api := &fakeStaffMFAAuthAPI{
		fakeStaffAuthAPI: base,
		verifyResult: service.StaffLoginResult{
			StaffID: 7, Email: "admin@example.test", DisplayName: "Admin",
			SessionToken: "mfa-session-token", CSRFToken: "mfa-csrf-token",
			ExpiresAt: time.Now().Add(time.Hour),
		},
	}
	limiter := newStaffLoginLimiter()
	for attempt := 0; attempt < staffLoginAccountFailureLimit-1; attempt++ {
		finish, _, allowed := limiter.begin("192.0.2.78", "admin@example.test")
		if !allowed {
			t.Fatalf("precondition failure %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, limiter, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","code":"123456"}`))
	request.RemoteAddr = "192.0.2.78:1234"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("successful MFA status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 3 {
		t.Fatalf("MFA verification issued %d cookies, want session, root CSRF and legacy-path cleanup", len(cookies))
	}
	sessionIssued, rootCSRFIssued, legacyCSRFCleared := false, false, false
	for _, cookie := range cookies {
		if !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
			t.Errorf("MFA cookie has incorrect security attributes: %+v", cookie)
		}
		switch {
		case cookie.Name == staffSessionCookieName && cookie.Path == staffAuthCookiePath:
			sessionIssued = true
			if !cookie.HttpOnly || cookie.Value != "mfa-session-token" {
				t.Errorf("MFA session cookie has unsafe attributes: %+v", cookie)
			}
		case cookie.Name == staffCSRFCookieName && cookie.Path == staffCSRFCookiePath:
			rootCSRFIssued = true
			if cookie.HttpOnly || cookie.Value != "mfa-csrf-token" || cookie.MaxAge < 1 {
				t.Errorf("unexpected MFA CSRF cookie attributes: %+v", cookie)
			}
		case cookie.Name == staffCSRFCookieName && cookie.Path == staffAuthCookiePath:
			legacyCSRFCleared = true
			if cookie.HttpOnly || cookie.Value != "" || cookie.MaxAge >= 0 {
				t.Errorf("legacy CSRF cookie was not safely expired: %+v", cookie)
			}
		default:
			t.Errorf("unexpected MFA cookie: %+v", cookie)
		}
	}
	if !sessionIssued || !rootCSRFIssued || !legacyCSRFCleared {
		t.Errorf("MFA cookie set is incomplete: session=%v root_csrf=%v legacy_cleanup=%v",
			sessionIssued, rootCSRFIssued, legacyCSRFCleared)
	}
	if strings.Contains(recorder.Body.String(), "mfa-session-token") || strings.Contains(recorder.Body.String(), "mfa-csrf-token") {
		t.Fatal("MFA verification response exposed raw session credentials")
	}
	finish, _, allowed := limiter.begin("192.0.2.78", "admin@example.test")
	if !allowed {
		t.Fatal("account limiter was not reset after successful MFA")
	}
	finish(LoginOutcomeNeutral)
}

func TestStaffMFAVerificationCountsTOTPAndRecoveryCodesInOneAccountBucket(t *testing.T) {
	api := &fakeStaffMFAAuthAPI{
		fakeStaffAuthAPI: &fakeStaffAuthAPI{},
		verifyResult:     service.StaffLoginResult{StaffID: 7, Email: "admin@example.test"},
		verifyErr:        service.ErrInvalidMFACode,
	}
	limiter := newStaffLoginLimiter()
	handler := NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, limiter, true)

	// A numeric six-digit value is routed through TOTP accounting; a canonical
	// recovery-code value is routed through Recovery Code accounting.
	for attempt, code := range []string{"000000", "ABCDEFGH234567XY"} {
		challenge := strings.Repeat(string(rune('A'+attempt)), 43)
		request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
			strings.NewReader(fmt.Sprintf(`{"challenge_token":%q,"code":%q}`, challenge, code)))
		request.RemoteAddr = fmt.Sprintf("198.51.100.%d:1234", attempt+1)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "https://admin.example.test")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("second-factor failure %d (code length %d) status = %d, want 401; body=%s",
				attempt+1, len(code), recorder.Code, recorder.Body.String())
		}
	}

	// Add 18 more failures while alternating methods and source IPs. The
	// common MFA account budget must be exhausted regardless of the method.
	for attempt := 2; attempt < staffLoginGlobalFailureLimit; attempt++ {
		begin := limiter.beginTOTPAuthentication
		if attempt%2 == 1 {
			begin = limiter.beginRecoveryCodeAuthentication
		}
		finish, _, allowed := begin(
			fmt.Sprintf("direct-mfa-source-%d", attempt+1), "admin@example.test",
		)
		if !allowed {
			t.Fatalf("direct second-factor failure %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}

	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(fmt.Sprintf(`{"challenge_token":%q,"code":%q}`,
			strings.Repeat("Z", 43), "ABCDEFGH234567XY")))
	request.RemoteAddr = "198.51.100.250:1234"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("TOTP/recovery shared global bucket status = %d, want 429; body=%s",
			recorder.Code, recorder.Body.String())
	}
	if api.verifyCalls != 2 {
		t.Fatalf("VerifyMFA calls = %d, want 2; blocked request must not reach verification", api.verifyCalls)
	}
}

type identityRecordingStaffLoginLimiter struct {
	*staffLoginLimiter
	lastMFAIdentity string
	mfaBeginCalls   int
}

func (l *identityRecordingStaffLoginLimiter) BeginMFAIPOnly(
	ctx context.Context, clientIP string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	l.lastMFAIdentity = ""
	l.mfaBeginCalls++
	return l.staffLoginLimiter.BeginMFAIPOnly(ctx, clientIP)
}

func (l *identityRecordingStaffLoginLimiter) BeginMFAAccountAuthentication(
	ctx context.Context, clientIP, email string, recoveryCode bool,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	l.lastMFAIdentity = email
	l.mfaBeginCalls++
	return l.staffLoginLimiter.BeginMFAAccountAuthentication(ctx, clientIP, email, recoveryCode)
}

func (l *identityRecordingStaffLoginLimiter) BeginTOTPAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	l.lastMFAIdentity = email
	l.mfaBeginCalls++
	return l.staffLoginLimiter.BeginTOTPAuthentication(ctx, clientIP, email)
}

func (l *identityRecordingStaffLoginLimiter) BeginRecoveryCodeAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	l.lastMFAIdentity = email
	l.mfaBeginCalls++
	return l.staffLoginLimiter.BeginRecoveryCodeAuthentication(ctx, clientIP, email)
}

func TestUnknownMFAChallengeUsesIPOnlyAndNeverUsesTokenAsAccountIdentity(t *testing.T) {
	api := &fakeStaffMFAAuthAPI{
		fakeStaffAuthAPI:  &fakeStaffAuthAPI{},
		verifyErr:         service.ErrInvalidMFACode,
		challengeEmailErr: service.ErrInvalidMFACode,
	}
	limiter := &identityRecordingStaffLoginLimiter{staffLoginLimiter: newStaffLoginLimiter()}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, limiter, true)

	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB","code":"000000"}`))
	request.RemoteAddr = "198.51.100.222:1234"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unknown challenge status = %d, want %d; body=%s",
			recorder.Code, http.StatusUnauthorized, recorder.Body.String())
	}
	if limiter.mfaBeginCalls != 1 || limiter.lastMFAIdentity != "" {
		t.Fatalf("MFA limiter identity = %q in %d calls; unknown challenge must use IP-only limiting",
			limiter.lastMFAIdentity, limiter.mfaBeginCalls)
	}
	if api.verifyCalls != 1 {
		t.Fatalf("VerifyMFA calls = %d, want 1 after the IP-only limiter permits the request", api.verifyCalls)
	}
}

func TestStaffMFAVerificationFailsClosedWhenChallengeIdentityLookupFails(t *testing.T) {
	api := &fakeStaffMFAAuthAPI{
		fakeStaffAuthAPI:  &fakeStaffAuthAPI{},
		verifyErr:         service.ErrInvalidMFACode,
		challengeEmailErr: errors.New("database unavailable"),
	}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(
		fakePinger{}, testLogger(), nil, api, newStaffLoginLimiter(), true,
	)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB","code":"000000"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("identity backend error status = %d, want 503; body=%s", recorder.Code, recorder.Body.String())
	}
	if api.verifyCalls != 0 {
		t.Fatalf("VerifyMFA calls = %d, want 0 after identity lookup failure", api.verifyCalls)
	}
}

func TestStaffLogoutRequiresCSRFAndPreservesSessionOnRejection(t *testing.T) {
	for _, test := range []struct {
		name       string
		csrfCookie string
		csrfHeader string
	}{
		{name: "missing CSRF token"},
		{name: "wrong CSRF token", csrfCookie: "wrong-csrf-token", csrfHeader: "wrong-csrf-token"},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &fakeStaffAuthAPI{authIdentity: domain.StaffSessionIdentity{
				StaffID: 7, Email: "staff@example.test",
				CSRFTokenHash: auth.HashToken("expected-csrf-token"),
				ExpiresAt:     time.Now().Add(time.Hour), MFAAuthenticated: true,
			}}
			handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
			request := httptest.NewRequest(http.MethodPost, "https://staff.example.test/api/v1/staff/auth/logout", nil)
			request.Header.Set("Origin", "https://staff.example.test")
			request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "active-session-cookie"})
			if test.csrfCookie != "" {
				request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: test.csrfCookie})
			}
			if test.csrfHeader != "" {
				request.Header.Set("X-CSRF-Token", test.csrfHeader)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden || api.logoutCalls != 0 {
				t.Fatalf("status/logout calls = %d/%d, want 403/0; body=%s",
					response.Code, api.logoutCalls, response.Body.String())
			}
			if got := response.Header().Values("Set-Cookie"); len(got) != 0 {
				t.Fatalf("CSRF rejection changed authentication cookies: %v", got)
			}
		})
	}
}

func TestStaffMFAVerifyRejectsCrossOriginBeforeChallengeUse(t *testing.T) {
	api := &fakeStaffMFAAuthAPI{fakeStaffAuthAPI: &fakeStaffAuthAPI{}}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(
		fakePinger{}, testLogger(), nil, api, newStaffLoginLimiter(), true,
	)
	request := httptest.NewRequest(http.MethodPost, "https://staff.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB","code":"123456"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://attacker.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || api.challengeLookups != 0 || api.verifyCalls != 0 {
		t.Fatalf("status/lookups/verifications = %d/%d/%d, want 403/0/0; body=%s",
			response.Code, api.challengeLookups, api.verifyCalls, response.Body.String())
	}
	if got := response.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("cross-origin MFA request emitted authentication cookies: %v", got)
	}
}

func TestStaffMFAVerifyRejectsWrongChallengeAndWrongCodeWithoutIssuingSession(t *testing.T) {
	for _, test := range []struct {
		name              string
		challengeEmailErr error
	}{
		{name: "wrong challenge token", challengeEmailErr: service.ErrInvalidMFACode},
		{name: "wrong MFA code"},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &fakeStaffMFAAuthAPI{
				fakeStaffAuthAPI:  &fakeStaffAuthAPI{},
				verifyResult:      service.StaffLoginResult{StaffID: 9, Email: "staff@example.test"},
				verifyErr:         service.ErrInvalidMFACode,
				challengeEmailErr: test.challengeEmailErr,
			}
			handler := NewHandlerWithStaffAuthAndLoginLimiter(
				fakePinger{}, testLogger(), nil, api, newStaffLoginLimiter(), true,
			)
			request := httptest.NewRequest(http.MethodPost, "https://staff.example.test/api/v1/staff/auth/mfa/verify",
				strings.NewReader(`{"challenge_token":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB","code":"000000"}`))
			request.RemoteAddr = "192.0.2.80:1234"
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Origin", "https://staff.example.test")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized || api.verifyCalls != 1 {
				t.Fatalf("status/verifications = %d/%d, want 401/1; body=%s",
					response.Code, api.verifyCalls, response.Body.String())
			}
			if len(response.Result().Cookies()) != 0 || strings.Contains(response.Body.String(), "staff_session") {
				t.Fatalf("invalid MFA proof created or exposed a session: cookies=%v body=%s",
					response.Result().Cookies(), response.Body.String())
			}
		})
	}
}

func TestStaffSessionManagementUsesCurrentAccountAndProtectsAllMutations(t *testing.T) {
	const (
		currentToken = "current-session-cookie"
		csrfToken    = "session-management-csrf"
	)
	identity := domain.StaffSessionIdentity{
		StaffID: 74, Email: "staff@example.test", Roles: []string{"administrator"},
		CSRFTokenHash: auth.HashToken(csrfToken),
		ExpiresAt:     time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	api := &fakeStaffAuthAPI{
		authIdentity: identity,
		sessions: []domain.StaffSessionInfo{
			{ID: 11, UserAgent: "Browser A", IPAddress: "192.0.2.10", CreatedAt: time.Now().Add(-time.Hour), LastSeenAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), IsCurrent: true},
			{ID: 12, UserAgent: "Browser B", IPAddress: "192.0.2.11", CreatedAt: time.Now().Add(-2 * time.Hour), LastSeenAt: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Hour)},
		},
		revokeOthersCount: 1,
	}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)

	get := httptest.NewRequest(http.MethodGet, "https://staff.example.test/api/v1/staff/auth/sessions", nil)
	get.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: currentToken})
	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK || api.listSessionsCalls != 1 ||
		api.listSessionsStaffID != identity.StaffID || api.listSessionsToken != currentToken {
		t.Fatalf("list status/calls/staff/token = %d/%d/%d/%q; body=%s",
			getResponse.Code, api.listSessionsCalls, api.listSessionsStaffID, api.listSessionsToken, getResponse.Body.String())
	}
	for _, expected := range []string{`"id":11`, `"user_agent":"Browser A"`, `"is_current":true`, `"ip_address":"192.0.2.10"`} {
		if !strings.Contains(getResponse.Body.String(), expected) {
			t.Errorf("sessions response missing %q: %s", expected, getResponse.Body.String())
		}
	}
	for _, secret := range []string{currentToken, csrfToken, "token_hash", "csrf_token_hash"} {
		if strings.Contains(getResponse.Body.String(), secret) {
			t.Errorf("sessions response leaked secret %q: %s", secret, getResponse.Body.String())
		}
	}

	mutation := func(method, path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "https://staff.example.test"+path, nil)
		request.Header.Set("Origin", "https://staff.example.test")
		request.Header.Set("X-CSRF-Token", csrfToken)
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: currentToken})
		request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	firstOthersResponse := mutation(http.MethodPost, "/api/v1/staff/auth/sessions/revoke-others")
	if firstOthersResponse.Code != http.StatusOK || api.revokeOthersCalls != 1 ||
		api.revokeOthersStaffID != identity.StaffID || api.revokeOthersToken != currentToken ||
		!strings.Contains(firstOthersResponse.Body.String(), `"revoked_count":1`) {
		t.Fatalf("revoke-others status/calls/staff/token/body = %d/%d/%d/%q/%s",
			firstOthersResponse.Code, api.revokeOthersCalls, api.revokeOthersStaffID, api.revokeOthersToken, firstOthersResponse.Body.String())
	}

	revokeResponse := mutation(http.MethodDelete, "/api/v1/staff/auth/sessions/12")
	if revokeResponse.Code != http.StatusNoContent || api.revokeSessionCalls != 1 ||
		api.revokeSessionStaffID != identity.StaffID || api.revokeSessionID != 12 ||
		api.revokeSessionToken != currentToken {
		t.Fatalf("revoke session status/calls/staff/id/token = %d/%d/%d/%d/%q; body=%s",
			revokeResponse.Code, api.revokeSessionCalls, api.revokeSessionStaffID,
			api.revokeSessionID, api.revokeSessionToken, revokeResponse.Body.String())
	}

	api.revokeSessionErr = domain.ErrNotFound
	foreignResponse := mutation(http.MethodDelete, "/api/v1/staff/auth/sessions/999")
	if foreignResponse.Code != http.StatusNotFound || api.revokeSessionCalls != 2 {
		t.Fatalf("foreign/unknown session status/calls = %d/%d, want 404/2; body=%s",
			foreignResponse.Code, api.revokeSessionCalls, foreignResponse.Body.String())
	}

	api.revokeSessionErr = nil
	api.revokeSessionCurrent = true
	currentResponse := mutation(http.MethodDelete, "/api/v1/staff/auth/sessions/11")
	if currentResponse.Code != http.StatusNoContent || len(currentResponse.Result().Cookies()) != 3 {
		t.Fatalf("revoking current session should clear the session cookie and both CSRF cookie paths; status=%d cookies=%v",
			currentResponse.Code, currentResponse.Result().Cookies())
	}
}

func TestCuratorCannotReadDraftInclusiveStaffCourseListings(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 88, Email: "curator@example.test", Roles: []string{"curator"},
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{
		listCoursesResult: []domain.Course{{ID: 4, Status: "draft", Title: "Secret draft"}},
		listLessonsResult: []domain.StaffLesson{{ID: 9, VersionStatus: "draft", Title: "Secret lesson"}},
	}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)
	for _, path := range []string{
		"/api/v1/staff/admin/courses",
		"/api/v1/staff/admin/courses/4/lessons",
	} {
		request := httptest.NewRequest(http.MethodGet, "https://staff.example.test"+path, nil)
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("C", 43)})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403; body=%s", path, response.Code, response.Body.String())
		}
	}
	if authoring.listCoursesCalls != 0 || authoring.listLessonsCalls != 0 {
		t.Fatalf("curator reached draft-inclusive authoring projections: listCourses=%d listLessons=%d",
			authoring.listCoursesCalls, authoring.listLessonsCalls)
	}
}

func TestStaffListCoursesAllowsAdministratorToSeeDrafts(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{
		listCoursesResult: []domain.Course{{ID: 7, Status: "draft", Title: "Draft course"}},
	}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)
	request := httptest.NewRequest(http.MethodGet, "https://staff.example.test/api/v1/staff/admin/courses", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || authoring.listCoursesCalls != 1 {
		t.Fatalf("administrator draft course listing status/calls = %d/%d; body=%s",
			response.Code, authoring.listCoursesCalls, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "Draft course") || !strings.Contains(response.Body.String(), "\"status\":\"draft\"") {
		t.Fatalf("administrator did not receive draft course metadata: %s", response.Body.String())
	}
}

func TestStaffMeMigratesLegacyCSRFCookieToSPARootPath(t *testing.T) {
	const csrfToken = "legacy-csrf-token-for-migration"
	api := &fakeStaffAuthAPI{authIdentity: domain.StaffSessionIdentity{
		StaffID: 91, DisplayName: "Staff", Email: "staff@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	request := httptest.NewRequest(http.MethodGet, "https://staff.example.test/api/v1/staff/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "active-session-cookie"})
	request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("staff session check status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	rootCookieIssued, legacyCookieCleared := false, false
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name != staffCSRFCookieName {
			continue
		}
		switch cookie.Path {
		case staffCSRFCookiePath:
			rootCookieIssued = cookie.Value == csrfToken && !cookie.HttpOnly &&
				cookie.Secure && cookie.SameSite == http.SameSiteStrictMode && cookie.MaxAge > 0
		case staffAuthCookiePath:
			legacyCookieCleared = cookie.Value == "" && cookie.MaxAge < 0
		}
	}
	if !rootCookieIssued || !legacyCookieCleared {
		t.Fatalf("legacy CSRF cookie migration incomplete: root_issued=%v legacy_cleared=%v cookies=%v",
			rootCookieIssued, legacyCookieCleared, response.Result().Cookies())
	}
}

func TestCSRFMatchesCurrentTokenWhenLegacyAndRootCookiesCoexist(t *testing.T) {
	const currentToken = "current-root-csrf-token"
	request := httptest.NewRequest(http.MethodPost, "https://staff.example.test/api/v1/staff/protected", nil)
	request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "stale-legacy-csrf-token"})
	request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: currentToken})
	request.Header.Set("X-CSRF-Token", currentToken)
	identity := domain.StaffSessionIdentity{CSRFTokenHash: auth.HashToken(currentToken)}

	if !csrfMatches(request, identity) {
		t.Fatal("matching CSRF cookie was not found after a stale same-name cookie")
	}
}

func TestStaffMFAPreliminaryIPLimitRunsBeforeChallengeOwnerLookup(t *testing.T) {
	const clientIP = "198.51.100.220"
	limiter := newStaffLoginLimiter()
	for attempt := 0; attempt < staffLoginIPFailureLimit; attempt++ {
		finish, _, allowed, err := limiter.BeginMFAIPOnly(context.Background(), clientIP)
		if err != nil || !allowed {
			t.Fatalf("IP failure %d: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatal(err)
		}
	}
	api := &fakeStaffMFAAuthAPI{fakeStaffAuthAPI: &fakeStaffAuthAPI{}}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, limiter, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB","code":"000000"}`))
	request.RemoteAddr = clientIP + ":1234"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if api.challengeLookups != 0 || api.verifyCalls != 0 {
		t.Fatalf("preblocked request reached PostgreSQL/MFA: lookups=%d verify=%d", api.challengeLookups, api.verifyCalls)
	}
}

func TestStaffMFAStagedReservationCountsOneIPFailureAndOneAccountFailure(t *testing.T) {
	const clientIP, email = "203.0.113.230", "staff@example.test"
	limiter := newStaffLoginLimiter()
	ipFinish, _, allowed, err := limiter.BeginMFAIPOnly(context.Background(), clientIP)
	if err != nil || !allowed {
		t.Fatalf("IP reservation: allowed=%v err=%v", allowed, err)
	}
	accountFinish, _, allowed, err := limiter.BeginMFAAccountAuthentication(context.Background(), clientIP, email, false)
	if err != nil || !allowed {
		t.Fatalf("account reservation: allowed=%v err=%v", allowed, err)
	}
	if err := accountFinish(LoginOutcomeFailure); err != nil {
		t.Fatal(err)
	}
	if err := ipFinish(LoginOutcomeFailure); err != nil {
		t.Fatal(err)
	}
	keys := loginRateKeysForFactor(clientIP, email, staffLoginFactorTOTP)
	limiter.mu.Lock()
	ipFailures := limiter.entries[keys[0].value].Value.(*loginRateEntry).failures
	accountIPFailures := limiter.entries[keys[1].value].Value.(*loginRateEntry).failures
	globalFailures := limiter.entries[keys[3].value].Value.(*loginRateEntry).failures
	limiter.mu.Unlock()
	if ipFailures != 1 || accountIPFailures != 1 || globalFailures != 1 {
		t.Fatalf("staged failures IP/account-IP/global=%d/%d/%d; want 1/1/1", ipFailures, accountIPFailures, globalFailures)
	}
}

func TestTrustedProxyClientIPIsPersistedForMFASessionDeviceMetadata(t *testing.T) {
	const frontendIP, clientIP = "172.30.250.10", "198.51.100.88"
	api := &fakeStaffMFAAuthAPI{fakeStaffAuthAPI: &fakeStaffAuthAPI{}, verifyResult: service.StaffLoginResult{
		StaffID: 7, Email: "admin@example.test", DisplayName: "Admin",
		SessionToken: "mfa-session-token", CSRFToken: "mfa-csrf-token", ExpiresAt: time.Now().Add(time.Hour),
	}}
	handler := WithTrustedProxyCIDRs(
		NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, newStaffLoginLimiter(), true),
		mustParseTrustedProxyCIDRs(t, frontendIP+"/32"),
	)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/mfa/verify",
		strings.NewReader(`{"challenge_token":"CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC","code":"123456"}`))
	request.RemoteAddr = frontendIP + ":8080"
	request.Header.Set("X-Real-IP", clientIP)
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("MFA status=%d body=%s", response.Code, response.Body.String())
	}
	if api.deviceIP != clientIP {
		t.Fatalf("saved session IP=%q; want trusted client IP %q, not frontend %q", api.deviceIP, clientIP, frontendIP)
	}
}

func TestStaffLoginIPBucketsAreIndependentForDifferentClients(t *testing.T) {
	limiter := newStaffLoginLimiter()
	firstIP, secondIP := "198.51.100.31", "198.51.100.32"
	for attempt := 0; attempt < staffLoginIPFailureLimit; attempt++ {
		finish, _, allowed, err := limiter.BeginPasswordAuthentication(context.Background(), firstIP, fmt.Sprintf("user-%d@example.test", attempt))
		if err != nil || !allowed {
			t.Fatalf("first IP attempt %d: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, allowed, err := limiter.BeginPasswordAuthentication(context.Background(), firstIP, "another@example.test"); err != nil || allowed {
		t.Fatalf("first IP should be blocked: allowed=%v err=%v", allowed, err)
	}
	finish, _, allowed, err := limiter.BeginPasswordAuthentication(context.Background(), secondIP, "another@example.test")
	if err != nil || !allowed {
		t.Fatalf("second IP was blocked by first IP failures: allowed=%v err=%v", allowed, err)
	}
	if err := finish(LoginOutcomeNeutral); err != nil {
		t.Fatal(err)
	}
}
