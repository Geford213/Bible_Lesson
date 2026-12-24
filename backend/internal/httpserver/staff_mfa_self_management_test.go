package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

type fakeStaffMFASelfManagementAPI struct {
	*fakeStaffAuthAPI
	status               identityapi.StaffMFAStatus
	statusCalls          int
	statusStaffID        int64
	startResult          staffMFADeviceRotationStart
	startErr             error
	startCalls           int
	startStaffID         int64
	startSessionToken    string
	startPassword        string
	startTOTP            string
	completeCodes        []string
	completeErr          error
	completeCalls        int
	completeStaffID      int64
	completeRotationID   int64
	completeSessionToken string
	completeTOTP         string
	cancelErr            error
	cancelCalls          int
	cancelStaffID        int64
	cancelRotationID     int64
	cancelSessionToken   string
	rotateCodes          []string
	rotateErr            error
	rotateCalls          int
	rotateStaffID        int64
	rotateSessionToken   string
	rotatePassword       string
	rotateTOTP           string
}

func (f *fakeStaffMFASelfManagementAPI) GetStaffMFAStatus(_ context.Context, staffID int64) (identityapi.StaffMFAStatus, error) {
	f.statusCalls++
	f.statusStaffID = staffID
	return f.status, nil
}

func (f *fakeStaffMFASelfManagementAPI) StartStaffMFADeviceRotation(
	_ context.Context, staffID int64, sessionToken, password, totp string,
) (staffMFADeviceRotationStart, error) {
	f.startCalls++
	f.startStaffID, f.startSessionToken = staffID, sessionToken
	f.startPassword, f.startTOTP = password, totp
	return f.startResult, f.startErr
}

func (f *fakeStaffMFASelfManagementAPI) CompleteStaffMFADeviceRotation(
	_ context.Context, staffID, rotationID int64, sessionToken, newTOTP string,
) ([]string, error) {
	f.completeCalls++
	f.completeStaffID, f.completeRotationID = staffID, rotationID
	f.completeSessionToken, f.completeTOTP = sessionToken, newTOTP
	return f.completeCodes, f.completeErr
}

func (f *fakeStaffMFASelfManagementAPI) CancelStaffMFADeviceRotation(
	_ context.Context, staffID, rotationID int64, sessionToken string,
) error {
	f.cancelCalls++
	f.cancelStaffID, f.cancelRotationID = staffID, rotationID
	f.cancelSessionToken = sessionToken
	return f.cancelErr
}

func (f *fakeStaffMFASelfManagementAPI) RotateStaffMFARecoveryCodes(
	_ context.Context, staffID int64, sessionToken, password, totp string,
) ([]string, error) {
	f.rotateCalls++
	f.rotateStaffID, f.rotateSessionToken = staffID, sessionToken
	f.rotatePassword, f.rotateTOTP = password, totp
	return f.rotateCodes, f.rotateErr
}

const (
	selfMFATestSession = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	selfMFATestCSRF    = "self-mfa-csrf-token"
)

func newSelfMFAHandler(api *fakeStaffMFASelfManagementAPI) http.Handler {
	api.authIdentity = domain.StaffSessionIdentity{
		StaffID: 73, DisplayName: "Staff member", Email: "staff@example.test",
		Roles: []string{"curator"}, MFAAuthenticated: true,
		CSRFTokenHash: auth.HashToken(selfMFATestCSRF),
		ExpiresAt:     time.Now().Add(time.Hour), LastSeenAt: time.Now(),
	}
	return NewHandlerWithStaffAuthAndLoginLimiter(
		fakePinger{}, testLogger(), nil, api, newStaffLoginLimiter(), true,
	)
}

func newSelfMFARequest(handler http.Handler, method, path, body, session, csrf string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "https://admin.example.test"+path, strings.NewReader(body))
	request.Header.Set("Origin", "https://admin.example.test")
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		request.Header.Set("X-CSRF-Token", csrf)
	}
	if session != "" {
		request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: session})
	}
	if csrf != "" {
		request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrf})
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestStaffMFASelfManagementStatusNeverExposesSecretMaterial(t *testing.T) {
	api := &fakeStaffMFASelfManagementAPI{
		fakeStaffAuthAPI: &fakeStaffAuthAPI{},
		status: identityapi.StaffMFAStatus{
			Enabled: true, DeviceConnected: true, RecoveryCodesRemaining: 7,
			DeviceRotationPending: true,
		},
	}
	handler := newSelfMFAHandler(api)
	recorder := newSelfMFARequest(handler, http.MethodGet,
		"/api/v1/staff/auth/mfa/status", "", selfMFATestSession, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	if api.statusCalls != 1 || api.statusStaffID != 73 {
		t.Fatalf("status API calls/staff ID = %d/%d, want 1/73", api.statusCalls, api.statusStaffID)
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{
		"totp_secret", "totp_uri", "secret", "secret_ciphertext",
		"pending_secret_ciphertext", "code_hash", "recovery_codes",
	} {
		if _, exists := body[forbidden]; exists {
			t.Fatalf("MFA status returned forbidden field %q", forbidden)
		}
	}
	if body["mfa_enabled"] != true || body["totp_device_connected"] != true ||
		body["recovery_codes_remaining"] != float64(7) {
		t.Fatalf("MFA status response is incomplete: %+v", body)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("MFA status must disable response caching")
	}
}

func TestStaffMFASelfManagementRequiresAuthenticatedOwnSessionAndCSRF(t *testing.T) {
	tests := []struct {
		name             string
		session          string
		csrfCookie       string
		csrfHeader       string
		mfaAuthenticated bool
		wantStatus       int
	}{
		{name: "unauthenticated", wantStatus: http.StatusUnauthorized},
		{name: "MFA not confirmed", session: selfMFATestSession, csrfCookie: selfMFATestCSRF, csrfHeader: selfMFATestCSRF, mfaAuthenticated: false, wantStatus: http.StatusForbidden},
		{name: "missing CSRF", session: selfMFATestSession, mfaAuthenticated: true, wantStatus: http.StatusForbidden},
		{name: "wrong CSRF", session: selfMFATestSession, csrfCookie: selfMFATestCSRF, csrfHeader: "wrong-csrf", mfaAuthenticated: true, wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeStaffMFASelfManagementAPI{fakeStaffAuthAPI: &fakeStaffAuthAPI{}}
			handler := newSelfMFAHandler(api)
			api.authIdentity.MFAAuthenticated = tt.mfaAuthenticated
			// Cookie and header are distinct inputs, including mismatched values.
			request := httptest.NewRequest(http.MethodPost,
				"https://admin.example.test/api/v1/staff/auth/mfa/device/rotation/start",
				strings.NewReader(`{"current_password":"password","current_totp":"123456"}`))
			request.Header.Set("Origin", "https://admin.example.test")
			request.Header.Set("Content-Type", "application/json")
			if tt.csrfHeader != "" {
				request.Header.Set("X-CSRF-Token", tt.csrfHeader)
			}
			if tt.session != "" {
				request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: tt.session})
			}
			if tt.csrfCookie != "" {
				request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: tt.csrfCookie})
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if api.startCalls != 0 {
				t.Fatalf("self-management operation reached service %d times", api.startCalls)
			}
		})
	}
}

func TestStaffMFASelfManagementCannotChooseAnotherStaffID(t *testing.T) {
	api := &fakeStaffMFASelfManagementAPI{fakeStaffAuthAPI: &fakeStaffAuthAPI{}}
	handler := newSelfMFAHandler(api)
	recorder := newSelfMFARequest(handler, http.MethodPost,
		"/api/v1/staff/auth/mfa/recovery-codes/rotate",
		`{"staff_id":999,"current_password":"password","current_totp":"123456"}`,
		selfMFATestSession, selfMFATestCSRF)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for foreign staff ID in strict request DTO; body=%s", recorder.Code, recorder.Body.String())
	}
	if api.rotateCalls != 0 {
		t.Fatalf("foreign-ID request reached service %d times", api.rotateCalls)
	}
}

func TestStaffMFADeviceRotationStartReturnsOnePendingSecretWithoutLoggingIt(t *testing.T) {
	const pendingSecret = "JBSWY3DPEHPK3PXP"
	api := &fakeStaffMFASelfManagementAPI{
		fakeStaffAuthAPI: &fakeStaffAuthAPI{},
		startResult: staffMFADeviceRotationStart{
			RotationID: 91, TOTPSecret: pendingSecret,
			TOTPUri:   "otpauth://totp/Слово%3Astaff%40example.test?secret=" + pendingSecret + "&issuer=Слово&algorithm=SHA1&digits=6&period=30",
			ExpiresAt: time.Now().Add(10 * time.Minute),
		},
	}
	handler := newSelfMFAHandler(api)
	recorder := newSelfMFARequest(handler, http.MethodPost,
		"/api/v1/staff/auth/mfa/device/rotation/start",
		`{"current_password":"correct password","current_totp":"123456"}`,
		selfMFATestSession, selfMFATestCSRF)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", recorder.Code, recorder.Body.String())
	}
	if api.startCalls != 1 || api.startStaffID != 73 ||
		api.startSessionToken != selfMFATestSession ||
		api.startPassword != "correct password" || api.startTOTP != "123456" {
		t.Fatalf("unexpected start MFA arguments: %+v", api)
	}
	if !strings.Contains(recorder.Body.String(), pendingSecret) ||
		strings.Contains(recorder.Body.String(), "session_token") ||
		strings.Contains(recorder.Body.String(), "csrf_token") {
		t.Fatalf("unexpected device rotation response: %s", recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("device rotation response must disable caching")
	}
}

func TestStaffMFARecoveryCodeRotationUsesRedisLimiter(t *testing.T) {
	api := &fakeStaffMFASelfManagementAPI{
		fakeStaffAuthAPI: &fakeStaffAuthAPI{},
		rotateErr:        errInvalidMFAReauthentication,
	}
	handler := newSelfMFAHandler(api)
	makeRequest := func() *httptest.ResponseRecorder {
		return newSelfMFARequest(handler, http.MethodPost,
			"/api/v1/staff/auth/mfa/recovery-codes/rotate",
			`{"current_password":"invalid","current_totp":"000000"}`,
			selfMFATestSession, selfMFATestCSRF)
	}
	for attempt := 0; attempt < staffLoginAccountFailureLimit; attempt++ {
		response := makeRequest()
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status=%d, want 401; body=%s", attempt+1, response.Code, response.Body.String())
		}
	}
	blocked := makeRequest()
	if blocked.Code != http.StatusTooManyRequests || blocked.Header().Get("Retry-After") == "" {
		t.Fatalf("blocked request status/Retry-After=%d/%q, want rate limit", blocked.Code, blocked.Header().Get("Retry-After"))
	}
	if api.rotateCalls != staffLoginAccountFailureLimit {
		t.Fatalf("rotate service calls=%d, want exactly %d", api.rotateCalls, staffLoginAccountFailureLimit)
	}
}

func TestStaffMFARecoveryCodesAreReturnedOnlyAfterSuccessfulAtomicRotation(t *testing.T) {
	codes := []string{"ABCD-EFGH-IJKL-MNOP"}
	api := &fakeStaffMFASelfManagementAPI{
		fakeStaffAuthAPI: &fakeStaffAuthAPI{},
		rotateCodes:      codes,
	}
	handler := newSelfMFAHandler(api)
	recorder := newSelfMFARequest(handler, http.MethodPost,
		"/api/v1/staff/auth/mfa/recovery-codes/rotate",
		`{"current_password":"correct password","current_totp":"123456"}`,
		selfMFATestSession, selfMFATestCSRF)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if api.rotateCalls != 1 || api.rotateStaffID != 73 ||
		api.rotateSessionToken != selfMFATestSession ||
		api.rotatePassword != "correct password" || api.rotateTOTP != "123456" {
		t.Fatalf("unexpected recovery rotation arguments: %+v", api)
	}
	if !strings.Contains(recorder.Body.String(), codes[0]) ||
		strings.Contains(recorder.Body.String(), "totp_secret") ||
		strings.Contains(recorder.Body.String(), "code_hash") {
		t.Fatalf("unexpected recovery-code rotation response: %s", recorder.Body.String())
	}
}

func TestIsStaffMFARecoveryCode(t *testing.T) {
	tests := []struct {
		name  string
		code  string
		valid bool
	}{
		{name: "canonical", code: "ABCDEFGH234567XY", valid: true},
		{name: "lowercase with separators", code: "abcd-efgh-2345-67xy", valid: true},
		{name: "surrounding whitespace", code: " ABCDEFGH234567XY ", valid: true},
		{name: "wrong length", code: "ABCDEFGH234567X", valid: false},
		{name: "invalid base32 digit", code: "ABCDEFGH234567X8", valid: false},
		{name: "punctuation", code: "ABCDEFGH234567X!", valid: false},
		{name: "embedded whitespace", code: "ABCD EFGH234567XY", valid: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isStaffMFARecoveryCode(tt.code); got != tt.valid {
				t.Fatalf("isStaffMFARecoveryCode(%q) = %v, want %v", tt.code, got, tt.valid)
			}
		})
	}
}
