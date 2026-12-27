package servicehttp

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
)

const InternalServiceTokenHeader = "X-Internal-Service-Token"

// RequireInternalToken protects service-only HTTP endpoints. The gateway
// must overwrite this header with its configured token before proxying.
func RequireInternalToken(token string, next http.Handler) http.Handler {
	token = strings.TrimSpace(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			writeInternalError(w, http.StatusServiceUnavailable, "internal_auth_not_configured")
			return
		}
		provided := r.Header.Get(InternalServiceTokenHeader)
		if len(provided) != len(token) ||
			subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			writeInternalError(w, http.StatusUnauthorized, "internal_service_auth_required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeInternalError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
