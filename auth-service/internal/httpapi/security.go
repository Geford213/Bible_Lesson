package httpapi

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

func sameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		return false
	}
	origin := origins[0]
	if origin == "" || strings.TrimSpace(origin) != origin || strings.ContainsAny(origin, "?#") {
		return false
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" ||
		parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" ||
		parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return false
	}
	originScheme := strings.ToLower(parsed.Scheme)
	if originScheme != "http" && originScheme != "https" {
		return false
	}
	requestScheme, ok := effectiveRequestScheme(r)
	if !ok || originScheme != requestScheme {
		return false
	}
	originHost, originPort, ok := normalizedOriginAuthority(parsed.Host, originScheme)
	if !ok {
		return false
	}
	requestHost, requestPort, ok := normalizedOriginAuthority(r.Host, requestScheme)
	return ok && strings.EqualFold(originHost, requestHost) && originPort == requestPort
}

// X-Forwarded-Proto is accepted only when the trusted edge proxy has sanitized
// the header. Deployments must keep Auth Service private behind the gateway.
func effectiveRequestScheme(r *http.Request) (string, bool) {
	if r.TLS != nil {
		return "https", true
	}
	values := r.Header.Values("X-Forwarded-Proto")
	if len(values) == 0 {
		return "http", true
	}
	if len(values) != 1 {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(values[0])) {
	case "http":
		return "http", true
	case "https":
		return "https", true
	default:
		return "", false
	}
}

func normalizedOriginAuthority(authority, scheme string) (string, int, bool) {
	if authority == "" || strings.ContainsAny(authority, " \t\r\n") {
		return "", 0, false
	}
	parsed, err := url.Parse("//" + authority)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Path != "" ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return "", 0, false
	}
	if strings.HasSuffix(authority, ":") {
		return "", 0, false
	}
	hostname := strings.ToLower(parsed.Hostname())
	if hostname == "" || strings.ContainsAny(hostname, "%/\\,") {
		return "", 0, false
	}
	port := 0
	rawPort := parsed.Port()
	if rawPort == "" {
		switch scheme {
		case "http":
			port = 80
		case "https":
			port = 443
		default:
			return "", 0, false
		}
	} else {
		for _, digit := range rawPort {
			if digit < '0' || digit > '9' {
				return "", 0, false
			}
		}
		parsedPort, parseErr := strconv.Atoi(rawPort)
		if parseErr != nil || parsedPort < 1 || parsedPort > 65535 {
			return "", 0, false
		}
		port = parsedPort
	}
	return hostname, port, true
}

func isUnsafeMethod(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func csrfMatches(r *http.Request, identity domain.StaffSessionIdentity) bool {
	headerToken := r.Header.Get("X-CSRF-Token")
	if headerToken == "" || len(headerToken) > 128 {
		return false
	}
	digest := auth.HashToken(headerToken)
	if subtle.ConstantTimeCompare(digest[:], identity.CSRFTokenHash[:]) != 1 {
		return false
	}
	for _, cookie := range r.Cookies() {
		if cookie.Name == staffCSRFCookieName && len(cookie.Value) <= 128 &&
			subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(headerToken)) == 1 {
			return true
		}
	}
	return false
}

// internalCSRFCredentialsProvided distinguishes legacy internal validation
// calls from callers that explicitly forward browser CSRF material.
func internalCSRFCredentialsProvided(r *http.Request) bool {
	if len(r.Header.Values("X-CSRF-Token")) > 0 {
		return true
	}
	for _, cookie := range r.Cookies() {
		if cookie.Name == staffCSRFCookieName {
			return true
		}
	}
	return false
}

// internalCSRFCredentialsMatch requires exactly one forwarded header and cookie
// and verifies both against the CSRF digest stored on the validated session.
func internalCSRFCredentialsMatch(r *http.Request, identity domain.StaffSessionIdentity) bool {
	if len(r.Header.Values("X-CSRF-Token")) != 1 {
		return false
	}
	cookieCount := 0
	for _, cookie := range r.Cookies() {
		if cookie.Name == staffCSRFCookieName {
			cookieCount++
		}
	}
	return cookieCount == 1 && csrfMatches(r, identity)
}

func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func (h *Handler) setStaffAuthCookies(w http.ResponseWriter, sessionToken, csrfToken string, expiresAt time.Time) {
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 0 {
		maxAge = 0
	}
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffSessionCookieName, Value: sessionToken, Path: staffAuthCookiePath,
		Expires: expiresAt, MaxAge: maxAge, HttpOnly: true,
		Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode,
	}).String())
	h.clearLegacyStaffCSRFCookie(w)
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: csrfToken, Path: staffCSRFCookiePath,
		Expires: expiresAt, MaxAge: maxAge, HttpOnly: false,
		Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode,
	}).String())
}

func (h *Handler) clearStaffAuthCookies(w http.ResponseWriter) {
	expired := time.Unix(1, 0).UTC()
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffSessionCookieName, Value: "", Path: staffAuthCookiePath,
		Expires: expired, MaxAge: -1, HttpOnly: true,
		Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode,
	}).String())
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: "", Path: staffCSRFCookiePath,
		Expires: expired, MaxAge: -1, HttpOnly: false,
		Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode,
	}).String())
	h.clearLegacyStaffCSRFCookie(w)
}

func (h *Handler) clearLegacyStaffCSRFCookie(w http.ResponseWriter) {
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: "", Path: staffAuthCookiePath,
		Expires: time.Unix(1, 0).UTC(), MaxAge: -1, HttpOnly: false,
		Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode,
	}).String())
}

func (h *Handler) refreshStaffCSRFCookieForSPA(w http.ResponseWriter, r *http.Request, identity domain.StaffSessionIdentity) {
	var token string
	for _, cookie := range r.Cookies() {
		if cookie.Name != staffCSRFCookieName || cookie.Value == "" || len(cookie.Value) > 128 {
			continue
		}
		digest := auth.HashToken(cookie.Value)
		if subtle.ConstantTimeCompare(digest[:], identity.CSRFTokenHash[:]) == 1 {
			token = cookie.Value
			break
		}
	}
	if token == "" {
		return
	}
	maxAge := int(time.Until(identity.ExpiresAt).Seconds())
	if maxAge < 1 {
		return
	}
	h.clearLegacyStaffCSRFCookie(w)
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: token, Path: staffCSRFCookiePath,
		Expires: identity.ExpiresAt, MaxAge: maxAge, HttpOnly: false,
		Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode,
	}).String())
}

func normalizeStaffUserAgent(value string) string {
	value = strings.ToValidUTF8(strings.TrimSpace(value), "")
	runes := []rune(value)
	if len(runes) > 512 {
		runes = runes[:512]
	}
	return string(runes)
}
