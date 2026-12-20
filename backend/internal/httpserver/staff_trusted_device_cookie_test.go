package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStaffTrustedDeviceCookieIsHttpOnlyAndScopedToStaffAPI(t *testing.T) {
	recorder := httptest.NewRecorder()
	expiresAt := time.Now().Add(72 * time.Hour)
	setStaffTrustedDeviceCookie(recorder, "signed-device-token", expiresAt, true)

	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Set-Cookie count = %d, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != staffTrustedDeviceCookieName || cookie.Value != "signed-device-token" ||
		cookie.Path != staffAuthCookiePath || !cookie.HttpOnly || !cookie.Secure ||
		cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge <= 0 ||
		!cookie.Expires.After(time.Now()) {
		t.Fatalf("trusted-device cookie attributes are unsafe or incomplete: %+v", cookie)
	}
}

func TestLogoutCookieClearingDoesNotRemoveTrustedDeviceCookie(t *testing.T) {
	recorder := httptest.NewRecorder()
	clearStaffAuthCookies(recorder, true)

	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == staffTrustedDeviceCookieName {
			t.Fatal("ordinary logout cleared the independent trusted-device cookie")
		}
	}
}
