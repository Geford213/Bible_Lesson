package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type authorizationMatrixAuthoring struct{ StaffAuthoringAPI }
type authorizationMatrixManagement struct{ StaffManagementAPI }
type authorizationMatrixConversations struct{ ConversationAPI }
type authorizationMatrixTelegram struct{ StaffTelegramAPI }
type authorizationMatrixLearning struct{ CuratorLearningAPI }
type authorizationMatrixReferral struct{ StaffReferralAPI }

func authorizationMatrixStaffHandler(identity domain.StaffSessionIdentity) http.Handler {
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	return NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
		fakePinger{}, testLogger(), nil, authAPI,
		authorizationMatrixAuthoring{},
		authorizationMatrixManagement{},
		authorizationMatrixConversations{},
		authorizationMatrixTelegram{},
		authorizationMatrixLearning{},
		authorizationMatrixReferral{},
		nil,
		newStaffLoginLimiter(),
		true,
	)
}

func TestAllProtectedStaffRoutesRequireMFAAuthenticatedSession(t *testing.T) {
	// Keep this list aligned with handlers.register. Login, MFA verification and
	// logout are intentionally excluded: each has its own authentication flow.
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/staff/auth/me"},
		{http.MethodGet, "/api/v1/staff/auth/sessions"},
		{http.MethodDelete, "/api/v1/staff/auth/sessions/12"},
		{http.MethodPost, "/api/v1/staff/auth/sessions/revoke-others"},
		{http.MethodPost, "/api/v1/staff/auth/password"},
		{http.MethodGet, "/api/v1/staff/auth/mfa/status"},
		{http.MethodPost, "/api/v1/staff/auth/mfa/device/rotation/start"},
		{http.MethodPost, "/api/v1/staff/auth/mfa/device/rotation/complete"},
		{http.MethodPost, "/api/v1/staff/auth/mfa/device/rotation/cancel"},
		{http.MethodPost, "/api/v1/staff/auth/mfa/recovery-codes/rotate"},

		{http.MethodPost, "/api/v1/staff/admin/import/docx/preview"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/import/docx"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/roles"},
		{http.MethodDelete, "/api/v1/staff/admin/staff/52/roles/curator"},
		{http.MethodGet, "/api/v1/staff/admin/courses"},
		{http.MethodGet, "/api/v1/staff/admin/courses/51/lessons"},
		{http.MethodGet, "/api/v1/staff/admin/lesson-versions/77/questions"},
		{http.MethodPost, "/api/v1/staff/admin/courses"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/lessons"},
		{http.MethodPut, "/api/v1/staff/admin/lesson-versions/77"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/publish"},
		{http.MethodPost, "/api/v1/staff/admin/lessons/61/revisions"},
		{http.MethodPost, "/api/v1/staff/admin/lesson-versions/77/questions"},
		{http.MethodPut, "/api/v1/staff/admin/lesson-versions/77/questions/88"},
		{http.MethodPost, "/api/v1/staff/admin/lesson-versions/77/publish"},
		{http.MethodGet, "/api/v1/staff/admin/staff"},
		{http.MethodPost, "/api/v1/staff/admin/staff"},
		{http.MethodPatch, "/api/v1/staff/admin/staff/52/status"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/reset-password"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/reset-mfa"},
		{http.MethodGet, "/api/v1/staff/admin/students"},
		{http.MethodPut, "/api/v1/staff/admin/students/88/curator"},
		{http.MethodDelete, "/api/v1/staff/admin/students/88/curator"},

		{http.MethodGet, "/api/v1/staff/conversations"},
		{http.MethodGet, "/api/v1/staff/conversations/unread"},
		{http.MethodGet, "/api/v1/staff/conversations/events"},
		{http.MethodGet, "/api/v1/staff/conversations/101/messages?before_message_id=202&limit=50"},
		{http.MethodPost, "/api/v1/staff/conversations/101/messages"},
		{http.MethodPost, "/api/v1/staff/conversations/101/read"},

		{http.MethodPost, "/api/v1/staff/students/88/conversation"},
		{http.MethodPut, "/api/v1/staff/students/88/label"},

		{http.MethodGet, "/api/v1/staff/course-learning/review-queue"},
		{http.MethodGet, "/api/v1/staff/course-learning/students"},
		{http.MethodGet, "/api/v1/staff/course-learning/students/88/courses/101/lessons"},
		{http.MethodGet, "/api/v1/staff/course-learning/students/88/courses/101/lessons/61/answers"},
		{http.MethodPost, "/api/v1/staff/course-learning/attempts/202/review"},

		{http.MethodGet, "/api/v1/staff/referral-link"},
		{http.MethodPost, "/api/v1/staff/referral-link"},

		{http.MethodGet, "/api/v1/staff/telegram/status"},
		{http.MethodGet, "/api/v1/staff/telegram/notifications"},
		{http.MethodGet, "/api/v1/staff/telegram/preferences"},
		{http.MethodPut, "/api/v1/staff/telegram/preferences"},
		{http.MethodPost, "/api/v1/staff/telegram/link-token"},
	}
	if len(routes) != 53 {
		t.Fatalf("protected staff route inventory contains %d entries, want 53", len(routes))
	}

	handler := authorizationMatrixStaffHandler(domain.StaffSessionIdentity{})
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			request := httptest.NewRequest(route.method, "https://staff.example.test"+route.path, strings.NewReader("{}"))
			request.Header.Set("Origin", "https://staff.example.test")
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401 for a request without a staff session; body=%s",
					response.Code, response.Body.String())
			}
		})
	}

	// A cookie alone is not enough: every protected route requires an MFA-verified session.
	preMFAIdentity := domain.StaffSessionIdentity{
		StaffID: 73, DisplayName: "Pending MFA", Email: "pending-mfa@example.test",
		Roles:     []string{"administrator", "curator"},
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: false,
	}
	preMFAHandler := authorizationMatrixStaffHandler(preMFAIdentity)
	for _, route := range routes {
		t.Run("without MFA/"+route.method+" "+route.path, func(t *testing.T) {
			request := httptest.NewRequest(route.method,
				"https://staff.example.test"+route.path, strings.NewReader("{}"))
			request.Header.Set("Origin", "https://staff.example.test")
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
			response := httptest.NewRecorder()
			preMFAHandler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden ||
				!strings.Contains(response.Body.String(), "mfa_session_required") {
				t.Fatalf("status/body = %d %s, want 403 mfa_session_required",
					response.Code, response.Body.String())
			}
		})
	}
}

func TestAllProtectedStaffMutationRoutesRequireCSRF(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 73, DisplayName: "Staff", Email: "staff@example.test",
		Roles:     []string{"administrator", "curator"},
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	handler := authorizationMatrixStaffHandler(identity)
	mutations := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/staff/auth/password"},
		{http.MethodDelete, "/api/v1/staff/auth/sessions/12"},
		{http.MethodPost, "/api/v1/staff/auth/sessions/revoke-others"},
		{http.MethodPost, "/api/v1/staff/auth/mfa/device/rotation/start"},
		{http.MethodPost, "/api/v1/staff/auth/mfa/device/rotation/complete"},
		{http.MethodPost, "/api/v1/staff/auth/mfa/device/rotation/cancel"},
		{http.MethodPost, "/api/v1/staff/auth/mfa/recovery-codes/rotate"},

		{http.MethodPost, "/api/v1/staff/admin/import/docx/preview"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/import/docx"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/roles"},
		{http.MethodDelete, "/api/v1/staff/admin/staff/52/roles/curator"},
		{http.MethodPost, "/api/v1/staff/admin/courses"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/lessons"},
		{http.MethodPut, "/api/v1/staff/admin/lesson-versions/77"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/publish"},
		{http.MethodPost, "/api/v1/staff/admin/lessons/61/revisions"},
		{http.MethodPost, "/api/v1/staff/admin/lesson-versions/77/questions"},
		{http.MethodPut, "/api/v1/staff/admin/lesson-versions/77/questions/88"},
		{http.MethodPost, "/api/v1/staff/admin/lesson-versions/77/publish"},
		{http.MethodPost, "/api/v1/staff/admin/staff"},
		{http.MethodPatch, "/api/v1/staff/admin/staff/52/status"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/reset-password"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/reset-mfa"},
		{http.MethodPut, "/api/v1/staff/admin/students/88/curator"},
		{http.MethodDelete, "/api/v1/staff/admin/students/88/curator"},

		{http.MethodPost, "/api/v1/staff/conversations/101/messages"},
		{http.MethodPost, "/api/v1/staff/conversations/101/read"},
		{http.MethodPost, "/api/v1/staff/students/88/conversation"},
		{http.MethodPut, "/api/v1/staff/students/88/label"},
		{http.MethodPost, "/api/v1/staff/course-learning/attempts/202/review"},
		{http.MethodPost, "/api/v1/staff/referral-link"},
		{http.MethodPut, "/api/v1/staff/telegram/preferences"},
		{http.MethodPost, "/api/v1/staff/telegram/link-token"},
	}
	if len(mutations) != 33 {
		t.Fatalf("protected staff mutation inventory contains %d entries, want 33", len(mutations))
	}

	for _, mutation := range mutations {
		t.Run(mutation.method+" "+mutation.path, func(t *testing.T) {
			request := httptest.NewRequest(mutation.method,
				"https://staff.example.test"+mutation.path, strings.NewReader("{}"))
			request.Header.Set("Origin", "https://staff.example.test")
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
			// Deliberately omit both the CSRF cookie and request header.
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden ||
				!strings.Contains(response.Body.String(), "csrf_token_invalid") {
				t.Fatalf("status/body = %d %s, want 403 csrf_token_invalid",
					response.Code, response.Body.String())
			}
		})
	}
}

func TestCuratorCannotInvokeAnyAdministrativeMutationRoute(t *testing.T) {
	const csrfToken = "authorization-matrix-csrf-token"
	identity := domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Curator", Email: "curator@example.test",
		Roles: []string{"curator"}, CSRFTokenHash: auth.HashToken(csrfToken),
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	handler := authorizationMatrixStaffHandler(identity)

	mutations := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/staff/admin/import/docx/preview"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/import/docx"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/roles"},
		{http.MethodDelete, "/api/v1/staff/admin/staff/52/roles/curator"},
		{http.MethodPost, "/api/v1/staff/admin/courses"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/lessons"},
		{http.MethodPut, "/api/v1/staff/admin/lesson-versions/77"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/publish"},
		{http.MethodPost, "/api/v1/staff/admin/lessons/61/revisions"},
		{http.MethodPost, "/api/v1/staff/admin/lesson-versions/77/questions"},
		{http.MethodPut, "/api/v1/staff/admin/lesson-versions/77/questions/88"},
		{http.MethodPost, "/api/v1/staff/admin/lesson-versions/77/publish"},
		{http.MethodPost, "/api/v1/staff/admin/staff"},
		{http.MethodPatch, "/api/v1/staff/admin/staff/52/status"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/reset-password"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/reset-mfa"},
		{http.MethodPut, "/api/v1/staff/admin/students/88/curator"},
		{http.MethodDelete, "/api/v1/staff/admin/students/88/curator"},
	}
	if len(mutations) != 18 {
		t.Fatalf("administrative mutation inventory contains %d entries, want 18", len(mutations))
	}

	for _, mutation := range mutations {
		t.Run(mutation.method+" "+mutation.path, func(t *testing.T) {
			request := httptest.NewRequest(mutation.method,
				"https://staff.example.test"+mutation.path, strings.NewReader("{}"))
			request.Header.Set("Origin", "https://staff.example.test")
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
			request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
			request.Header.Set("X-CSRF-Token", csrfToken)

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 for curator; body=%s",
					response.Code, response.Body.String())
			}
		})
	}
}

func TestUnrecognizedStaffRoleCannotEnterRoleProtectedAPIAreas(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 73, DisplayName: "Other staff", Email: "other@example.test",
		Roles: []string{"content_editor"}, CSRFTokenHash: auth.HashToken("unused-csrf"),
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	handler := authorizationMatrixStaffHandler(identity)

	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/staff/admin/courses"},
		{http.MethodGet, "/api/v1/staff/conversations"},
		{http.MethodGet, "/api/v1/staff/course-learning/review-queue"},
		{http.MethodGet, "/api/v1/staff/referral-link"},
		{http.MethodGet, "/api/v1/staff/telegram/status"},
		{http.MethodPut, "/api/v1/staff/students/88/label"},
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			request := httptest.NewRequest(route.method, "https://staff.example.test"+route.path, strings.NewReader("{}"))
			request.Header.Set("Origin", "https://staff.example.test")
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
			if route.method != http.MethodGet {
				request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "unused-csrf"})
				request.Header.Set("X-CSRF-Token", "unused-csrf")
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 for an unrecognized staff role; body=%s",
					response.Code, response.Body.String())
			}
		})
	}
}

func TestAllMiniAppStudentDataRoutesRequireExchangedSession(t *testing.T) {
	const botToken = "authorization-matrix-mini-app-bot-token"
	handler := NewHandlerWithTelegramMiniApp(http.NotFoundHandler(), MiniAppDependencies{
		BotToken: botToken, Sessions: &fakeMiniAppSessionStore{},
	})
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/miniapp/registration"},
		{http.MethodGet, "/api/v1/miniapp/bootstrap"},
		{http.MethodGet, "/api/v1/miniapp/conversation"},
		{http.MethodPost, "/api/v1/miniapp/conversation/read"},
		{http.MethodGet, "/api/v1/miniapp/conversation/unread"},
		{http.MethodGet, "/api/v1/miniapp/conversation/messages?before_message_id=55"},
		{http.MethodPost, "/api/v1/miniapp/conversation/messages"},
		{http.MethodGet, "/api/v1/miniapp/courses/51"},
		{http.MethodPost, "/api/v1/miniapp/courses/51/start"},
		{http.MethodGet, "/api/v1/miniapp/course-runs/61/lessons"},
		{http.MethodPost, "/api/v1/miniapp/course-runs/61/lessons/71/start"},
		{http.MethodGet, "/api/v1/miniapp/lesson-enrollments/81/questions/91"},
		{http.MethodPost, "/api/v1/miniapp/lesson-enrollments/81/questions/91/answer"},
		{http.MethodPost, "/api/v1/miniapp/lesson-enrollments/81/questions/navigate"},
		{http.MethodPost, "/api/v1/miniapp/lesson-enrollments/81/complete"},
	}
	if len(routes) != 15 {
		t.Fatalf("protected Mini App route inventory contains %d entries, want 15", len(routes))
	}
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			request := httptest.NewRequest(route.method,
				"https://mini.example.test"+route.path, strings.NewReader("{}"))
			request.Header.Set("Content-Type", "application/json")
			if isUnsafeMethod(route.method) {
				// Exercise the session-cookie guard with a valid same-origin
				// request. Cross-origin/missing-Origin rejection is covered by
				// the dedicated Mini App request-security middleware tests.
				request.Header.Set("Origin", "https://mini.example.test")
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401 without an exchanged Mini App session; body=%s",
					response.Code, response.Body.String())
			}
		})
	}
}

type authorizationMatrixMiniAppConversationAPI struct {
	miniAppTestConversationAPI
	createCalls int
}

func (api *authorizationMatrixMiniAppConversationAPI) CreateStudentMiniAppMessage(
	_ context.Context,
	params domain.CreateStudentMiniAppConversationMessageParams,
) (domain.ConversationMessage, error) {
	api.createCalls++
	return domain.ConversationMessage{ConversationID: params.ConversationID}, nil
}

func TestMiniAppRejectsCallerSuppliedStudentAndConversationIDs(t *testing.T) {
	const botToken = "miniapp-idor-body-test-token"
	now := time.Now().UTC()
	initData := makeMiniAppInitData(botToken, `{"id":1234567,"first_name":"Student A"}`, now)
	user, err := validateTelegramWebAppInitData(initData, botToken, now)
	if err != nil {
		t.Fatalf("validate Telegram initData: %v", err)
	}
	sessions := &fakeMiniAppSessionStore{}
	token, _, err := sessions.CreateFromInitData(context.Background(), user, initData)
	if err != nil {
		t.Fatalf("create Mini App session: %v", err)
	}
	conversations := &authorizationMatrixMiniAppConversationAPI{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: miniAppTestStudentRegistrar{},
		Conversations: conversations, Sessions: sessions,
	})

	request := httptest.NewRequest(http.MethodPost,
		"https://mini.example.test/api/v1/miniapp/conversation/messages",
		strings.NewReader(`{"body_text":"hello","idempotency_key":"message-1","student_id":999,"conversation_id":888}`))
	request.Header.Set("Origin", "https://mini.example.test")
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("forged identity fields status = %d, want 400; body=%s",
			response.Code, response.Body.String())
	}
	if conversations.createCalls != 0 {
		t.Fatalf("forged identity fields reached message persistence %d times", conversations.createCalls)
	}
}

func TestUnsupportedStaffRolesAreDeniedForEveryRoleProtectedStaffRoute(t *testing.T) {
	const csrfToken = "authorization-matrix-all-roles-csrf-token"
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/staff/admin/import/docx/preview"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/import/docx"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/roles"},
		{http.MethodDelete, "/api/v1/staff/admin/staff/52/roles/curator"},
		{http.MethodGet, "/api/v1/staff/admin/courses"},
		{http.MethodGet, "/api/v1/staff/admin/courses/51/lessons"},
		{http.MethodGet, "/api/v1/staff/admin/lesson-versions/77/questions"},
		{http.MethodPost, "/api/v1/staff/admin/courses"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/lessons"},
		{http.MethodPut, "/api/v1/staff/admin/lesson-versions/77"},
		{http.MethodPost, "/api/v1/staff/admin/courses/51/publish"},
		{http.MethodPost, "/api/v1/staff/admin/lessons/61/revisions"},
		{http.MethodPost, "/api/v1/staff/admin/lesson-versions/77/questions"},
		{http.MethodPut, "/api/v1/staff/admin/lesson-versions/77/questions/88"},
		{http.MethodPost, "/api/v1/staff/admin/lesson-versions/77/publish"},
		{http.MethodGet, "/api/v1/staff/admin/staff"},
		{http.MethodPost, "/api/v1/staff/admin/staff"},
		{http.MethodPatch, "/api/v1/staff/admin/staff/52/status"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/reset-password"},
		{http.MethodPost, "/api/v1/staff/admin/staff/52/reset-mfa"},
		{http.MethodGet, "/api/v1/staff/admin/students"},
		{http.MethodPut, "/api/v1/staff/admin/students/88/curator"},
		{http.MethodDelete, "/api/v1/staff/admin/students/88/curator"},

		{http.MethodGet, "/api/v1/staff/conversations"},
		{http.MethodGet, "/api/v1/staff/conversations/unread"},
		{http.MethodGet, "/api/v1/staff/conversations/events"},
		{http.MethodGet, "/api/v1/staff/conversations/101/messages?before_message_id=202&limit=50"},
		{http.MethodPost, "/api/v1/staff/conversations/101/messages"},
		{http.MethodPost, "/api/v1/staff/conversations/101/read"},

		{http.MethodPost, "/api/v1/staff/students/88/conversation"},
		{http.MethodPut, "/api/v1/staff/students/88/label"},

		{http.MethodGet, "/api/v1/staff/course-learning/review-queue"},
		{http.MethodGet, "/api/v1/staff/course-learning/students"},
		{http.MethodGet, "/api/v1/staff/course-learning/students/88/courses/101/lessons"},
		{http.MethodGet, "/api/v1/staff/course-learning/students/88/courses/101/lessons/61/answers"},
		{http.MethodPost, "/api/v1/staff/course-learning/attempts/202/review"},

		{http.MethodGet, "/api/v1/staff/referral-link"},
		{http.MethodPost, "/api/v1/staff/referral-link"},

		{http.MethodGet, "/api/v1/staff/telegram/status"},
		{http.MethodGet, "/api/v1/staff/telegram/notifications"},
		{http.MethodGet, "/api/v1/staff/telegram/preferences"},
		{http.MethodPut, "/api/v1/staff/telegram/preferences"},
		{http.MethodPost, "/api/v1/staff/telegram/link-token"},
	}
	if len(routes) != 43 {
		t.Fatalf("role-protected staff route inventory contains %d entries, want 43", len(routes))
	}

	for _, roles := range [][]string{nil, {"student"}, {"content_editor"}} {
		roleLabel := "no_roles"
		if len(roles) != 0 {
			roleLabel = roles[0]
		}
		t.Run(roleLabel, func(t *testing.T) {
			identity := domain.StaffSessionIdentity{
				StaffID: 73, DisplayName: "Unprivileged", Email: "unprivileged@example.test",
				Roles: roles, CSRFTokenHash: auth.HashToken(csrfToken),
				ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
			}
			handler := authorizationMatrixStaffHandler(identity)
			for _, route := range routes {
				t.Run(route.method+" "+route.path, func(t *testing.T) {
					request := httptest.NewRequest(route.method,
						"https://staff.example.test"+route.path, strings.NewReader("{}"))
					request.Header.Set("Origin", "https://staff.example.test")
					request.Header.Set("Content-Type", "application/json")
					request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
					if route.method != http.MethodGet {
						request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
						request.Header.Set("X-CSRF-Token", csrfToken)
					}
					response := httptest.NewRecorder()
					handler.ServeHTTP(response, request)
					if response.Code != http.StatusForbidden {
						t.Fatalf("status = %d, want 403 for role %q; body=%s",
							response.Code, roleLabel, response.Body.String())
					}
				})
			}
		})
	}
}

func TestAdministratorIsDeniedFromCuratorOnlyStaffRoutes(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 41, DisplayName: "Admin", Email: "admin@example.test",
		Roles: []string{"administrator"}, CSRFTokenHash: auth.HashToken("admin-curator-boundary-csrf"),
		ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	handler := authorizationMatrixStaffHandler(identity)
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/staff/conversations"},
		{http.MethodGet, "/api/v1/staff/conversations/unread"},
		{http.MethodGet, "/api/v1/staff/conversations/events"},
		{http.MethodGet, "/api/v1/staff/conversations/101/messages"},
		{http.MethodPost, "/api/v1/staff/conversations/101/messages"},
		{http.MethodPost, "/api/v1/staff/conversations/101/read"},
		{http.MethodPost, "/api/v1/staff/students/88/conversation"},
		{http.MethodGet, "/api/v1/staff/referral-link"},
		{http.MethodPost, "/api/v1/staff/referral-link"},
		{http.MethodPost, "/api/v1/staff/course-learning/attempts/202/review"},
	}
	const csrfToken = "admin-curator-boundary-csrf"
	for _, route := range routes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			request := httptest.NewRequest(route.method,
				"https://staff.example.test"+route.path, strings.NewReader("{}"))
			request.Header.Set("Origin", "https://staff.example.test")
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
			if route.method != http.MethodGet {
				request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfToken})
				request.Header.Set("X-CSRF-Token", csrfToken)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("administrator status = %d, want 403 for curator-only route; body=%s",
					response.Code, response.Body.String())
			}
		})
	}
}
