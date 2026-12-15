package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestCatalogAPIJSONEscapesUserSuppliedMarkup(t *testing.T) {
	payload := "<script>alert('stored-xss')</script><img src=x onerror=alert('xss')>"
	description := payload
	handler := NewHandler(fakePinger{}, testLogger(), fakeCatalogAPI{
		courses: []domain.Course{{
			ID: 1, Slug: "user-content", Title: payload, Description: &description,
		}},
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/courses", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	body := recorder.Body.String()
	if strings.Contains(body, "<script") || strings.Contains(body, "<img") || !strings.Contains(body, "\\u003cscript") {
		t.Fatalf("user markup was not escaped in JSON response: %s", body)
	}

	var response map[string]any
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatalf("decode API response: %v", err)
	}
	courses, ok := response["courses"].([]any)
	if !ok || len(courses) != 1 {
		t.Fatalf("unexpected courses payload: %#v", response["courses"])
	}
	course, ok := courses[0].(map[string]any)
	if !ok || course["title"] != payload || course["description"] != payload {
		t.Fatalf("JSON response changed user text: %#v", courses[0])
	}
}

func TestCatalogAPIDoesNotGrantCrossOriginCORS(t *testing.T) {
	handler := NewHandler(fakePinger{}, testLogger(), fakeCatalogAPI{courses: []domain.Course{}})

	for _, method := range []string{http.MethodGet, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			request := httptest.NewRequest(method, "/api/v1/courses", nil)
			request.Header.Set("Origin", "https://attacker.example")
			request.Header.Set("Access-Control-Request-Method", http.MethodPost)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			for _, name := range []string{
				"Access-Control-Allow-Origin",
				"Access-Control-Allow-Credentials",
				"Access-Control-Allow-Methods",
				"Access-Control-Allow-Headers",
			} {
				if got := recorder.Header().Get(name); got != "" {
					t.Errorf("%s unexpectedly grants cross-origin access: %q", name, got)
				}
			}
		})
	}
}

func TestCatalogAPIHidesInternalErrorDetails(t *testing.T) {
	internal := errors.New("pq: password=do-not-disclose SELECT * FROM students at /srv/app/repository.go:123")
	handler := NewHandler(fakePinger{}, testLogger(), fakeCatalogAPI{err: internal})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/courses", nil))

	if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), "internal_error") {
		t.Fatalf("status/body = %d/%q, want generic internal error", recorder.Code, recorder.Body.String())
	}
	for _, secret := range []string{"do-not-disclose", "SELECT", "/srv/app", "repository.go"} {
		if strings.Contains(recorder.Body.String(), secret) {
			t.Errorf("API error exposed internal detail %q: %s", secret, recorder.Body.String())
		}
	}
}

func TestStaffLoginRejectsOversizedRequestBody(t *testing.T) {
	api := &fakeStaffAuthAPI{}
	handler := NewHandlerWithStaffAuth(fakePinger{}, testLogger(), nil, api, true)
	body := "{\"email\":\"admin@example.test\",\"password\":\"" + strings.Repeat("x", maxStaffLoginBodyBytes) + "\"}"
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusRequestEntityTooLarge || api.loginCalls != 0 {
		t.Fatalf("oversized login status/calls = %d/%d, want 413/0; body=%s",
			recorder.Code, api.loginCalls, recorder.Body.String())
	}
}

func TestStaffCourseCreateRejectsMassAssignmentFields(t *testing.T) {
	const csrfToken = "csrf-mass-assignment-test-token"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, DisplayName: "Admin", Email: "admin@example.test",
		CSRFTokenHash: auth.HashToken(csrfToken), ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	authoring := &fakeStaffAuthoringAPI{}
	handler := NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(
		fakePinger{}, testLogger(), nil, authAPI, authoring, newStaffLoginLimiter(), true,
	)

	body := "{\"slug\":\"security-test\",\"title\":\"Security test\",\"description\":\"draft\",\"status\":\"published\",\"created_by_staff_id\":999,\"role\":\"administrator\"}"
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/admin/courses", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("A", 43)})
	request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
	request.Header.Set("X-CSRF-Token", csrfToken)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest || authoring.createCourseCalls != 0 {
		t.Fatalf("mass-assignment request status/service calls = %d/%d, want 400/0; body=%s",
			recorder.Code, authoring.createCourseCalls, recorder.Body.String())
	}
}

func TestMiniAppJSONDecoderRejectsOversizedRequestBody(t *testing.T) {
	body := "{\"value\":\"" + strings.Repeat("x", miniAppMaxBodyBytes) + "\"}"
	request := httptest.NewRequest(http.MethodPost, "/api/v1/miniapp/conversation/messages", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	var input struct{ Value string }
	if decodeMiniAppJSON(recorder, request, &input) {
		t.Fatal("Mini App decoder accepted a body larger than its configured limit")
	}
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "invalid_request") {
		t.Fatalf("oversized Mini App body status/body = %d/%q", recorder.Code, recorder.Body.String())
	}
}
