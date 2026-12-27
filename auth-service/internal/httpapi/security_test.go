package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

func TestStaffAuthCookiesPreserveBrowserContract(t *testing.T) {
	handler := &Handler{cookieSecure: true}
	expiresAt := time.Now().Add(time.Hour).Truncate(time.Second)
	recorder := httptest.NewRecorder()

	handler.setStaffAuthCookies(recorder, "opaque-session", "readable-csrf", expiresAt)

	var session, csrf *http.Cookie
	for _, cookie := range recorder.Result().Cookies() {
		switch {
		case cookie.Name == staffSessionCookieName && cookie.Path == staffAuthCookiePath:
			session = cookie
		case cookie.Name == staffCSRFCookieName && cookie.Path == staffCSRFCookiePath:
			csrf = cookie
		}
	}
	if session == nil {
		t.Fatal("staff session cookie was not set")
	}
	if session.Value != "opaque-session" || !session.HttpOnly || !session.Secure ||
		session.SameSite != http.SameSiteStrictMode || session.MaxAge <= 0 ||
		!session.Expires.Equal(expiresAt) {
		t.Fatalf("staff session cookie attributes changed: %+v", session)
	}
	if csrf == nil {
		t.Fatal("CSRF cookie was not set at the frontend-visible path")
	}
	if csrf.Value != "readable-csrf" || csrf.HttpOnly || !csrf.Secure ||
		csrf.SameSite != http.SameSiteStrictMode || csrf.MaxAge <= 0 ||
		!csrf.Expires.Equal(expiresAt) {
		t.Fatalf("CSRF cookie attributes changed: %+v", csrf)
	}
}

func TestClearStaffAuthCookiesRevokesCurrentAndLegacyPaths(t *testing.T) {
	handler := &Handler{cookieSecure: true}
	recorder := httptest.NewRecorder()

	handler.clearStaffAuthCookies(recorder)

	cleared := make(map[string]bool)
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.MaxAge < 0 && cookie.Value == "" && cookie.Secure &&
			cookie.SameSite == http.SameSiteStrictMode {
			cleared[cookie.Name+"|"+cookie.Path] = true
		}
	}
	for _, key := range []string{
		staffSessionCookieName + "|" + staffAuthCookiePath,
		staffCSRFCookieName + "|" + staffCSRFCookiePath,
		staffCSRFCookieName + "|" + staffAuthCookiePath,
	} {
		if !cleared[key] {
			t.Errorf("logout did not clear cookie %q", key)
		}
	}
}

func TestCSRFCredentialsMustMatchHeaderCookieAndSessionDigest(t *testing.T) {
	token := "csrf-token-regression"
	identity := domain.StaffSessionIdentity{CSRFTokenHash: auth.HashToken(token)}

	valid := httptest.NewRequest(http.MethodPost, "https://app.example/api/v1/staff/auth/password", nil)
	valid.Header.Set("X-CSRF-Token", token)
	valid.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: token})
	if !csrfMatches(valid, identity) || !internalCSRFCredentialsMatch(valid, identity) {
		t.Fatal("matching CSRF cookie/header/session digest was rejected")
	}

	wrongCookie := httptest.NewRequest(http.MethodPost, "https://app.example/api/v1/staff/auth/password", nil)
	wrongCookie.Header.Set("X-CSRF-Token", token)
	wrongCookie.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "other"})
	if csrfMatches(wrongCookie, identity) {
		t.Fatal("CSRF token was accepted when the cookie did not match")
	}

	wrongDigest := httptest.NewRequest(http.MethodPost, "https://app.example/api/v1/staff/auth/password", nil)
	wrongDigest.Header.Set("X-CSRF-Token", "other")
	wrongDigest.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "other"})
	if csrfMatches(wrongDigest, identity) {
		t.Fatal("CSRF token was accepted when the session digest did not match")
	}

	duplicate := httptest.NewRequest(http.MethodPost, "https://app.example/api/v1/staff/auth/password", nil)
	duplicate.Header.Set("X-CSRF-Token", token)
	duplicate.Header.Add("X-CSRF-Token", token)
	duplicate.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: token})
	if internalCSRFCredentialsMatch(duplicate, identity) {
		t.Fatal("duplicate forwarded CSRF headers must fail closed")
	}

	duplicateCookie := httptest.NewRequest(http.MethodPost, "https://app.example/api/v1/staff/auth/password", nil)
	duplicateCookie.Header.Set("X-CSRF-Token", token)
	duplicateCookie.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: token})
	duplicateCookie.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: token})
	if internalCSRFCredentialsMatch(duplicateCookie, identity) {
		t.Fatal("duplicate forwarded CSRF cookies must fail closed")
	}
}

func TestSameOriginUsesForwardedSchemeAndRejectsCrossOrigin(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "http://app.example/api/v1/staff/auth/password", nil)
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("Origin", "https://app.example")
	if !sameOrigin(request) {
		t.Fatal("same-origin HTTPS request behind the trusted TLS edge was rejected")
	}

	request.Header.Set("Origin", "https://evil.example")
	if sameOrigin(request) {
		t.Fatal("cross-origin request was accepted")
	}

	request.Header.Set("Origin", "https://app.example")
	request.Header.Add("Origin", "https://app.example")
	if sameOrigin(request) {
		t.Fatal("duplicate Origin headers must fail closed")
	}
}

func TestMiniAppSessionCookiePreservesTelegramWebAppContract(t *testing.T) {
	expiresAt := time.Now().Add(12 * time.Hour).Truncate(time.Second)
	recorder := httptest.NewRecorder()

	setMiniAppSessionCookie(recorder, "opaque-miniapp-session", expiresAt, true)

	var session *http.Cookie
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == miniAppSessionCookieName {
			session = cookie
			break
		}
	}
	if session == nil {
		t.Fatal("Mini App session cookie was not set")
	}
	if session.Value != "opaque-miniapp-session" || session.Path != "/api/v1/miniapp/" ||
		!session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteStrictMode ||
		session.MaxAge <= 0 || !session.Expires.Equal(expiresAt) {
		t.Fatalf("Mini App cookie attributes changed: %+v", session)
	}
}
