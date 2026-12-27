package servicehttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestValidateInternalServiceTokensRequiresStrongUniqueSecrets(t *testing.T) {
	if err := ValidateInternalServiceTokens(map[string]string{
		"user-service": "0123456789abcdef0123456789abcdef",
		"lessons":      "abcdef0123456789abcdef0123456789",
	}); err != nil {
		t.Fatalf("valid token set rejected: %v", err)
	}
	tests := []struct {
		name   string
		tokens map[string]string
	}{
		{name: "empty", tokens: map[string]string{}},
		{name: "short", tokens: map[string]string{"user-service": "short"}},
		{name: "duplicate", tokens: map[string]string{
			"user-service": "0123456789abcdef0123456789abcdef",
			"lessons":      "0123456789abcdef0123456789abcdef",
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateInternalServiceTokens(test.tokens); err == nil {
				t.Fatal("invalid token set accepted")
			}
		})
	}
}

func TestRequireInternalServiceTokenAuthenticatesAllowedPeer(t *testing.T) {
	tokens := map[string]string{
		"user-service": "0123456789abcdef0123456789abcdef",
		"lessons":      "abcdef0123456789abcdef0123456789",
	}
	handler := RequireInternalServiceToken(tokens, []string{"user-service"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, ok := InternalServiceCaller(r.Context())
		if !ok || caller != "user-service" {
			t.Fatalf("caller = %q, ok=%t", caller, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodPost, "/internal", nil)
	request.Header.Set(InternalServiceTokenHeader, tokens["user-service"])
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", response.Code)
	}
}

func TestRequireInternalServiceTokenRejectsUnknownPeerAndDuplicateHeaders(t *testing.T) {
	tokens := map[string]string{
		"user-service": "0123456789abcdef0123456789abcdef",
		"lessons":      "abcdef0123456789abcdef0123456789",
	}
	handler := RequireInternalServiceToken(tokens, []string{"user-service"}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	tests := []struct {
		name   string
		values []string
	}{
		{name: "missing"},
		{name: "unknown peer", values: []string{tokens["lessons"]}},
		{name: "duplicate same", values: []string{tokens["user-service"], tokens["user-service"]}},
		{name: "duplicate conflicting", values: []string{tokens["user-service"], tokens["lessons"]}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/internal", nil)
			for _, value := range test.values {
				request.Header.Add(InternalServiceTokenHeader, value)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", response.Code)
			}
		})
	}
}

func TestInternalServiceCallerIsNotPresentWithoutMiddleware(t *testing.T) {
	if caller, ok := InternalServiceCaller(context.Background()); ok || caller != "" {
		t.Fatalf("caller = %q, ok=%t; want empty identity", caller, ok)
	}
}

 
func TestRequireInternalServiceTokenRoutesAppliesCallerAndPathAllowlist(t *testing.T) {
	tokens := map[string]string{
		"user-service": "0123456789abcdef0123456789abcdef",
		"lessons_bot": "abcdef0123456789abcdef0123456789",
	}
	routes := []InternalServiceRoute{
		{Caller: "user-service", Method: http.MethodGet, Pattern: "/internal/v1/catalog/courses/{courseID}/lessons/{lessonID}"},
		{Caller: "lessons_bot", Method: http.MethodPost, Pattern: "/internal/v1/students/**"},
	}
	handler := RequireInternalServiceTokenRoutes(tokens, routes, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, ok := InternalServiceCaller(r.Context())
		if !ok {
			t.Fatal("authenticated caller missing from context")
		}
		w.Header().Set("X-Test-Caller", caller)
		w.WriteHeader(http.StatusNoContent)
	}))
	tests := []struct {
		name, caller, method, path string
		status int
	}{
		{name: "user can read referral metadata", caller: "user-service", method: http.MethodGet, path: "/internal/v1/catalog/courses/2/lessons/3", status: http.StatusNoContent},
		{name: "user cannot import lesson", caller: "user-service", method: http.MethodPost, path: "/internal/v1/lessons/courses/2/authoring/import-draft", status: http.StatusForbidden},
		{name: "bot can use student contract", caller: "lessons_bot", method: http.MethodPost, path: "/internal/v1/students/4/learning/enrollments", status: http.StatusNoContent},
		{name: "bot cannot read user-only catalog route", caller: "lessons_bot", method: http.MethodGet, path: "/internal/v1/catalog/courses/2/lessons/3", status: http.StatusForbidden},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, nil)
			request.Header.Set(InternalServiceTokenHeader, tokens[test.caller])
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			if test.status == http.StatusNoContent && response.Header().Get("X-Test-Caller") != test.caller {
				t.Fatalf("authenticated caller = %q, want %q", response.Header().Get("X-Test-Caller"), test.caller)
			}
		})
	}
}
