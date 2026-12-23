package httpserver

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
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

// effectiveRequestScheme uses the TLS connection when available. Behind the
// internal Nginx proxy, X-Forwarded-Proto is accepted only after Nginx has
// validated that the immediate peer belongs to TRUSTED_UPSTREAM_PROXY_CIDR.
// The explicit "untrusted" sentinel fails closed for other upstream peers.
func effectiveRequestScheme(r *http.Request) (string, bool) {
	if r.TLS != nil {
		return "https", true
	}

	values := r.Header.Values("X-Forwarded-Proto")
	if len(values) == 0 {
		// Direct HTTP is supported for local development and unit tests. The
		// production Nginx template always supplies a validated value/sentinel.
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

// normalizedOriginAuthority validates an origin authority and normalizes its
// effective port, so an omitted default port matches an explicit :80 or :443.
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

func sameOriginOrNoOrigin(r *http.Request) bool {
	return len(r.Header.Values("Origin")) == 0 || sameOrigin(r)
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
	// Browsers can send both the legacy API-scoped cookie and the new root-scoped
	// cookie during migration. Accept only the cookie that matches this session
	// and the request header, regardless of duplicate-cookie ordering.
	for _, cookie := range r.Cookies() {
		if cookie.Name == staffCSRFCookieName && len(cookie.Value) <= 128 &&
			subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(headerToken)) == 1 {
			return true
		}
	}
	return false
}

func isUnsafeMethod(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func staffHasRole(identity domain.StaffSessionIdentity, roleCode string) bool {
	for _, role := range identity.Roles {
		if role == roleCode {
			return true
		}
	}
	return false
}

// staffAdminMiddleware applies permissions for the whole /staff/admin/ namespace
// after normal session and CSRF validation. New routes therefore inherit
// default-deny for unassigned staff and administrator-only access for mutations.
func (h handlers) staffAdminMiddleware(next http.Handler) http.Handler {
	roleChecked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
		if !ok || identity.StaffID <= 0 {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}

		allowed := staffHasRole(identity, "administrator")
		if !isUnsafeMethod(r.Method) {
			allowed = allowed || staffHasRole(identity, "curator")
		}
		if !allowed {
			writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
			return
		}
		next.ServeHTTP(w, r)
	})
	return h.staffSessionMiddleware(roleChecked)
}


func (h handlers) csrfMatchesSession(r *http.Request, identity domain.StaffSessionIdentity, sessionToken string) bool {
	validator, hasModuleValidator := h.staffAuth.(staffSessionCSRFTokenValidator)
	if !hasModuleValidator {
		return csrfMatches(r, identity)
	}
	headerToken := r.Header.Get("X-CSRF-Token")
	if headerToken == "" || len(headerToken) > 128 {
		return false
	}
	cookieMatches := false
	for _, cookie := range r.Cookies() {
		if cookie.Name == staffCSRFCookieName && len(cookie.Value) <= 128 &&
			subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(headerToken)) == 1 {
			cookieMatches = true
			break
		}
	}
	return cookieMatches && validator.ValidateCSRFToken(r.Context(), sessionToken, headerToken) == nil
}

func (h handlers) staffSessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auditWriter := &staffAuditResponseWriter{ResponseWriter: w}
		w = auditWriter
		var auditIdentity *domain.StaffSessionIdentity
		defer func() {
			if shouldAuditStaffRequest(r) {
				h.recordStaffAudit(r, auditIdentity, staffAuditActionFromRequest(r), auditWriter.statusCode())
			}
		}()

		setNoStoreHeaders(w)
		sessionCookie, err := r.Cookie(staffSessionCookieName)
		if err != nil || sessionCookie.Value == "" {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}

		identity, err := h.staffAuth.AuthenticateSession(r.Context(), sessionCookie.Value)
		if errors.Is(err, service.ErrInvalidStaffSession) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		if err != nil {
			h.writeInternalError(w, err, "ошибка проверки сессии сотрудника")
			return
		}
		if identity.StaffID <= 0 || identity.Email == "" || identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		auditIdentity = &identity
		if !identity.MFAAuthenticated {
			writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "mfa_session_required"})
			return
		}

		if isUnsafeMethod(r.Method) {
			if !sameOrigin(r) {
				writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
				return
			}
			if !h.csrfMatchesSession(r, identity, sessionCookie.Value) {
				writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "csrf_token_invalid"})
				return
			}
		}
		if identity.MustChangePassword &&
			r.URL.Path != "/api/v1/staff/auth/me" &&
			r.URL.Path != "/api/v1/staff/auth/password" {
			writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "password_change_required"})
			return
		}
		if toucher, ok := h.staffAuth.(interface {
			TouchSession(context.Context, string, domain.StaffSessionIdentity) error
		}); ok {
			if err := toucher.TouchSession(r.Context(), sessionCookie.Value, identity); err != nil {
				if errors.Is(err, service.ErrInvalidStaffSession) {
					writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
					return
				}
				h.writeInternalError(w, err, "ошибка обновления активности сессии сотрудника")
				return
			}
		}
		ctx := context.WithValue(r.Context(), staffSessionContextKey{}, identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func setStaffAuthCookies(w http.ResponseWriter, sessionToken, csrfToken string, expiresAt time.Time, secure bool) {
	maxAge := int(time.Until(expiresAt).Seconds())
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffSessionCookieName, Value: sessionToken, Path: staffAuthCookiePath,
		Expires: expiresAt, MaxAge: maxAge, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
	clearLegacyStaffCSRFCookie(w, secure)
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: csrfToken, Path: staffCSRFCookiePath,
		Expires: expiresAt, MaxAge: maxAge, HttpOnly: false,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
}

// setStaffTrustedDeviceCookie is intentionally independent from the ordinary
// session cookies: logout revokes the session but must not forget this browser.
func setStaffTrustedDeviceCookie(w http.ResponseWriter, token string, expiresAt time.Time, secure bool) {
	maxAge := int(time.Until(expiresAt).Seconds())
	if token == "" || maxAge < 1 {
		return
	}
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffTrustedDeviceCookieName, Value: token, Path: staffAuthCookiePath,
		Expires: expiresAt, MaxAge: maxAge, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
}

func clearStaffTrustedDeviceCookie(w http.ResponseWriter, secure bool) {
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffTrustedDeviceCookieName, Value: "", Path: staffAuthCookiePath,
		Expires: time.Unix(1, 0).UTC(), MaxAge: -1, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
}

func clearStaffAuthCookies(w http.ResponseWriter, secure bool) {
	expired := time.Unix(1, 0).UTC()
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffSessionCookieName, Value: "", Path: staffAuthCookiePath,
		Expires: expired, MaxAge: -1, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: "", Path: staffCSRFCookiePath,
		Expires: expired, MaxAge: -1, HttpOnly: false,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
	clearLegacyStaffCSRFCookie(w, secure)
}

// clearLegacyStaffCSRFCookie removes the CSRF cookie issued before it was moved
// to the SPA root path. The path must match the old cookie's Path attribute.
func clearLegacyStaffCSRFCookie(w http.ResponseWriter, secure bool) {
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: "", Path: staffAuthCookiePath,
		Expires: time.Unix(1, 0).UTC(), MaxAge: -1, HttpOnly: false,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
}

// refreshStaffCSRFCookieForSPA migrates existing sessions without requiring users
// to log in again. Only a token whose digest matches the authenticated session
// may be reissued at the root path where the SPA can read it.
func refreshStaffCSRFCookieForSPA(
	w http.ResponseWriter,
	r *http.Request,
	identity domain.StaffSessionIdentity,
	secure bool,
) {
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
	clearLegacyStaffCSRFCookie(w, secure)
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: token, Path: staffCSRFCookiePath,
		Expires: identity.ExpiresAt, MaxAge: maxAge, HttpOnly: false,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
}
