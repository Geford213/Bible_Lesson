package servicehttp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const InternalServiceTokenHeader = "X-Internal-Service-Token"

type internalServiceCallerKey struct{}

// InternalServiceCaller returns the authenticated peer name for a request
// protected by RequireInternalServiceToken.
func InternalServiceCaller(ctx context.Context) (string, bool) {
	caller, ok := ctx.Value(internalServiceCallerKey{}).(string)
	return caller, ok && caller != ""
}

// ValidateInternalServiceTokens validates a complete set of independently
// generated peer credentials. Tokens must be at least 256 bits (32 bytes)
// and must not be reused across peers.
func ValidateInternalServiceTokens(tokens map[string]string) error {
	if len(tokens) == 0 {
		return errors.New("internal service token set is empty")
	}
	seen := make(map[string]string, len(tokens))
	for caller, token := range tokens {
		caller = strings.TrimSpace(caller)
		token = strings.TrimSpace(token)
		if caller == "" {
			return errors.New("internal service caller name is empty")
		}
		if len(token) < 32 {
			return fmt.Errorf("internal service token for %q must contain at least 32 bytes", caller)
		}
		if previous, exists := seen[token]; exists {
			return fmt.Errorf("internal service token is reused by %q and %q", previous, caller)
		}
		seen[token] = caller
	}
	return nil
}

// RequireInternalServiceToken authenticates one explicitly allowed peer.
// Duplicate header values are rejected rather than relying on Header.Get's
// first-value behavior. The caller identity is attached to request context.
func RequireInternalServiceToken(tokens map[string]string, allowedCallers []string, next http.Handler) http.Handler {
	allowed := make(map[string]string, len(allowedCallers))
	for _, caller := range allowedCallers {
		if token := strings.TrimSpace(tokens[caller]); token != "" {
			allowed[caller] = token
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values(InternalServiceTokenHeader)
		if len(values) != 1 || values[0] == "" {
			writeInternalError(w, http.StatusUnauthorized, "internal_service_auth_required")
			return
		}
		provided := values[0]
		for caller, expected := range allowed {
			if len(provided) == len(expected) &&
				subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1 {
				ctx := context.WithValue(r.Context(), internalServiceCallerKey{}, caller)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}
		writeInternalError(w, http.StatusUnauthorized, "internal_service_auth_required")
	})
}

// RequireInternalToken is retained for isolated legacy integrations. New
// service endpoints must use RequireInternalServiceToken and peer identities.
func RequireInternalToken(token string, next http.Handler) http.Handler {
	token = strings.TrimSpace(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values(InternalServiceTokenHeader)
		if token == "" {
			writeInternalError(w, http.StatusServiceUnavailable, "internal_auth_not_configured")
			return
		}
		if len(values) != 1 || len(values[0]) != len(token) ||
			subtle.ConstantTimeCompare([]byte(values[0]), []byte(token)) != 1 {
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

 
// InternalServiceRoute describes one method/path that a peer may call. Path
// segments written as {name} or * match exactly one non-empty segment;
// ** matches any remaining suffix.
type InternalServiceRoute struct {
	Caller  string
	Method  string
	Pattern string
}

// RequireInternalServiceTokenRoutes authenticates the peer and then applies a
// route-level allowlist. Having a valid service credential does not grant
// access to unrelated internal contracts owned by the same service.
func RequireInternalServiceTokenRoutes(tokens map[string]string, routes []InternalServiceRoute, next http.Handler) http.Handler {
	allowedCallers := make([]string, 0, len(tokens))
	for caller := range tokens {
		allowedCallers = append(allowedCallers, caller)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values(InternalServiceTokenHeader)
		if len(values) != 1 || values[0] == "" {
			writeInternalError(w, http.StatusUnauthorized, "internal_service_auth_required")
			return
		}
		caller := ""
		for _, candidate := range allowedCallers {
			expected := strings.TrimSpace(tokens[candidate])
			if len(values[0]) == len(expected) &&
				subtle.ConstantTimeCompare([]byte(values[0]), []byte(expected)) == 1 {
				caller = candidate
				break
			}
		}
		if caller == "" {
			writeInternalError(w, http.StatusUnauthorized, "internal_service_auth_required")
			return
		}
		for _, permission := range routes {
			if permission.Caller != caller {
				continue
			}
			if permission.Method != "" && permission.Method != "*" && permission.Method != r.Method {
				continue
			}
			if matchInternalServicePath(permission.Pattern, r.URL.Path) {
				ctx := context.WithValue(r.Context(), internalServiceCallerKey{}, caller)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}
		writeInternalError(w, http.StatusForbidden, "internal_service_scope_denied")
	})
}

func matchInternalServicePath(pattern, path string) bool {
	patternParts := strings.Split(strings.Trim(pattern, "/"), "/")
	pathParts := strings.Split(strings.Trim(path, "/"), "/")
	for i, part := range patternParts {
		if part == "**" {
			return true
		}
		if i >= len(pathParts) {
			return false
		}
		if part == "*" || (strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}")) {
			if pathParts[i] == "" {
				return false
			}
			continue
		}
		if part != pathParts[i] {
			return false
		}
	}
	return len(patternParts) == len(pathParts)
}
