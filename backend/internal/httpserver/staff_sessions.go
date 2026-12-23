package httpserver

import (
	"net"
	"net/http"
	"strings"

	
)

func (h handlers) staffListSessions(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	api, ok := h.staffAuth.(staffSessionManagementAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	sessions, err := api.ListSessions(r.Context(), identity, cookie.Value)
	if err != nil {
		h.writeAPIError(w, err, "получить активные сессии сотрудника")
		return
	}
	if sessions == nil {
		sessions = []staffSessionInfo{}
	}
	for i := range sessions {
		if strings.TrimSpace(sessions[i].UserAgent) == "" {
			sessions[i].UserAgent = "Неизвестное устройство"
		}
	}
	writeJSON(w, http.StatusOK, staffSessionsResponse{Sessions: sessions})
}

func (h handlers) staffRevokeSession(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	sessionID, ok := parsePositiveID(w, r.PathValue("sessionID"))
	if !ok {
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	api, ok := h.staffAuth.(staffSessionManagementAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	wasCurrent, err := api.RevokeSession(r.Context(), identity.StaffID, sessionID, cookie.Value)
	if err != nil {
		h.writeAPIError(w, err, "отозвать сессию сотрудника")
		return
	}
	if wasCurrent {
		clearStaffAuthCookies(w, h.cookieSecure)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	api, ok := h.staffAuth.(staffSessionManagementAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	count, err := api.RevokeOtherSessions(r.Context(), identity.StaffID, cookie.Value)
	if err != nil {
		h.writeAPIError(w, err, "завершить остальные сессии сотрудника")
		return
	}
	writeJSON(w, http.StatusOK, staffRevokeOthersResponse{RevokedCount: count})
}

func normalizeStaffUserAgent(value string) string {
	value = strings.ToValidUTF8(strings.TrimSpace(value), "")
	runes := []rune(value)
	if len(runes) > 512 {
		runes = runes[:512]
	}
	return string(runes)
}

// Only the direct TCP peer is trusted. Forwarded headers require explicit
// trusted-proxy configuration and are deliberately ignored here.
func staffRemoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.Trim(strings.TrimSpace(remoteAddr), "[]")
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	return ip.String()
}

func (h handlers) staffMe(w http.ResponseWriter, r *http.Request) {
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	sessionCookie, _ := r.Cookie(staffSessionCookieName)
	validator, _ := h.staffAuth.(staffSessionCSRFTokenValidator)
	sessionToken := ""
	if sessionCookie != nil {
		sessionToken = sessionCookie.Value
	}
	refreshStaffCSRFCookieForSPA(w, r, identity, sessionToken, validator, h.cookieSecure)
	writeJSON(w, http.StatusOK, staffMeResponse{
		Staff: staffIdentityResponse{
			ID: identity.StaffID, DisplayName: identity.DisplayName, Email: identity.Email,
			Roles: identity.Roles, MustChangePassword: identity.MustChangePassword,
		},
		ExpiresAt: identity.ExpiresAt,
	})
}
