package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type fakeMiniAppSessionStore struct {
	user      telegramWebAppUser
	token     string
	expiresAt time.Time
	replayed  bool
	revoked   bool
	revokeErr error
}

func (s *fakeMiniAppSessionStore) CreateFromInitData(_ context.Context, user telegramWebAppUser, _ string) (string, time.Time, error) {
	if s.replayed {
		return "", time.Time{}, ErrMiniAppInitDataReplay
	}
	s.replayed = true
	s.user = user
	s.token = strings.Repeat("A", 43)
	s.expiresAt = time.Now().Add(miniAppSessionTTL)
	return s.token, s.expiresAt, nil
}

func (s *fakeMiniAppSessionStore) Authenticate(_ context.Context, token string) (MiniAppSessionIdentity, error) {
	if s.revoked || token != s.token || token == "" {
		return MiniAppSessionIdentity{}, ErrInvalidMiniAppSession
	}
	return MiniAppSessionIdentity{User: s.user, ExpiresAt: s.expiresAt}, nil
}

func (s *fakeMiniAppSessionStore) Revoke(_ context.Context, token string) error {
	if token == s.token && s.revokeErr == nil {
		s.revoked = true
	}
	return s.revokeErr
}

func (s *fakeMiniAppSessionStore) RevokeAllForTelegramUser(_ context.Context, telegramID int64) error {
	if s.user.ID == telegramID && s.revokeErr == nil {
		s.revoked = true
	}
	return s.revokeErr
}

func TestMiniAppSessionExchangeSetsSecureHttpOnlyCookieAndAuthenticatesRequests(t *testing.T) {
	const botToken = "miniapp-cookie-test-token"
	initData := makeMiniAppInitData(botToken, `{"id":1234567,"first_name":"Иван"}`, time.Now().UTC())
	sessions := &fakeMiniAppSessionStore{}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/miniapp/") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		user, ok := miniAppSessionUserFromRequest(r)
		if !ok || user.ID != 1234567 {
			http.Error(w, "no authenticated Mini App identity", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler := NewHandlerWithTelegramMiniApp(next, MiniAppDependencies{
		BotToken: botToken, Students: miniAppTestStudentRegistrar{},
		Sessions: sessions, CookieSecure: true,
	})

	exchange := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/session", nil)
	exchange.Header.Set("Origin", "https://mini.example.test")
	exchange.Header.Set(miniAppInitDataHeader, initData)
	exchangeResponse := httptest.NewRecorder()
	handler.ServeHTTP(exchangeResponse, exchange)
	if exchangeResponse.Code != http.StatusNoContent {
		t.Fatalf("exchange status=%d body=%s", exchangeResponse.Code, exchangeResponse.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, cookie := range exchangeResponse.Result().Cookies() {
		if cookie.Name == miniAppSessionCookieName {
			sessionCookie = cookie
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || !sessionCookie.Secure ||
		sessionCookie.SameSite != http.SameSiteStrictMode || sessionCookie.Path != "/api/v1/miniapp/" {
		t.Fatalf("session cookie is missing or unsafe: %+v", sessionCookie)
	}
	request := httptest.NewRequest(http.MethodGet, "https://mini.example.test/api/v1/miniapp/private", nil)
	request.AddCookie(sessionCookie)
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("authenticated request status=%d body=%s", response.Code, response.Body.String())
	}
	outsideMiniApp := httptest.NewRequest(http.MethodGet, "https://mini.example.test/health/ready", nil)
	outsideResponse := httptest.NewRecorder()
	handler.ServeHTTP(outsideResponse, outsideMiniApp)
	if outsideResponse.Code != http.StatusNoContent {
		t.Fatalf("non-Mini App route was unexpectedly blocked: status=%d", outsideResponse.Code)
	}
}

func TestMiniAppSessionMiddlewareRejectsInitDataWithoutExchangedCookie(t *testing.T) {
	const botToken = "miniapp-no-cookie-test-token"
	initData := makeMiniAppInitData(botToken, `{"id":1234568,"first_name":"Пётр"}`, time.Now())
	handler := NewHandlerWithTelegramMiniApp(http.NotFoundHandler(), MiniAppDependencies{
		BotToken: botToken, Sessions: &fakeMiniAppSessionStore{},
	})
	request := httptest.NewRequest(http.MethodGet, "https://mini.example.test/api/v1/miniapp/bootstrap", nil)
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("initData-only request status=%d, want 401; body=%s", response.Code, response.Body.String())
	}
}

func TestMiniAppSessionExchangeRejectsCrossOriginAndReplay(t *testing.T) {
	const botToken = "miniapp-replay-test-token"
	initData := makeMiniAppInitData(botToken, `{"id":1234569,"first_name":"Мария"}`, time.Now())
	sessions := &fakeMiniAppSessionStore{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Sessions: sessions,
	})
	crossOrigin := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/session", nil)
	crossOrigin.Header.Set("Origin", "https://attacker.example")
	crossOrigin.Header.Set(miniAppInitDataHeader, initData)
	crossResponse := httptest.NewRecorder()
	handler.ServeHTTP(crossResponse, crossOrigin)
	if crossResponse.Code != http.StatusForbidden {
		t.Fatalf("cross-origin exchange status=%d, want 403", crossResponse.Code)
	}
	first := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/session", nil)
	first.Header.Set("Origin", "https://mini.example.test")
	first.Header.Set(miniAppInitDataHeader, initData)
	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, first)
	if firstResponse.Code != http.StatusNoContent {
		t.Fatalf("first exchange status=%d body=%s", firstResponse.Code, firstResponse.Body.String())
	}
	second := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/session", nil)
	second.Header.Set("Origin", "https://mini.example.test")
	second.Header.Set(miniAppInitDataHeader, initData)
	secondResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondResponse, second)
	if secondResponse.Code != http.StatusConflict || !strings.Contains(secondResponse.Body.String(), "telegram_auth_replayed") {
		t.Fatalf("replay status=%d body=%s, want 409 replay error", secondResponse.Code, secondResponse.Body.String())
	}
}

func TestMiniAppSessionRequiresSignedIdentityToMatchCookie(t *testing.T) {
	const botToken = "miniapp-session-identity-test-token"
	issuedAt := time.Now().UTC()
	cookieInitData := makeMiniAppInitData(botToken, `{"id":1234567,"first_name":"Владелец cookie"}`, issuedAt)
	otherInitData := makeMiniAppInitData(botToken, `{"id":7654321,"first_name":"Другой пользователь"}`, issuedAt)
	sessions := &fakeMiniAppSessionStore{}
	cookieUser, err := validateTelegramWebAppInitData(cookieInitData, botToken, issuedAt)
	if err != nil {
		t.Fatalf("validate cookie initData: %v", err)
	}
	token, _, err := sessions.CreateFromInitData(context.Background(), cookieUser, cookieInitData)
	if err != nil {
		t.Fatalf("create cookie session: %v", err)
	}
	students := &miniAppIdentityCapturingStudentRegistrar{}
	assignments := &miniAppCapturingStudentAssignmentProvisioner{Err: domain.ErrNoCurator}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken:           botToken,
		Students:           students,
		StudentAssignments: assignments,
		Conversations:      miniAppTestConversationAPI{unreadCount: 3},
		Sessions:           sessions,
	})

	matching := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/registration", nil)
	matching.Header.Set("Origin", "https://mini.example.test")
	matching.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	matching.Header.Set(miniAppInitDataHeader, cookieInitData)
	matchingResponse := httptest.NewRecorder()
	handler.ServeHTTP(matchingResponse, matching)
	if matchingResponse.Code != http.StatusNoContent {
		t.Fatalf("matching identity status=%d body=%s, want 204", matchingResponse.Code, matchingResponse.Body.String())
	}
	if students.Calls != 1 || students.TelegramID != cookieUser.ID || assignments.Calls != 1 || assignments.StudentID != 42 {
		t.Fatalf("student identity/automatic curator assignment from registration POST = %+v, want Telegram user %d and one assignment attempt", students, cookieUser.ID)
	}

	mismatched := httptest.NewRequest(http.MethodGet, "https://mini.example.test/api/v1/miniapp/conversation/unread", nil)
	mismatched.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	mismatched.Header.Set(miniAppInitDataHeader, otherInitData)
	mismatchedResponse := httptest.NewRecorder()
	handler.ServeHTTP(mismatchedResponse, mismatched)
	if mismatchedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("mismatched identity status=%d body=%s, want 401", mismatchedResponse.Code, mismatchedResponse.Body.String())
	}
	if students.Calls != 1 || assignments.Calls != 1 {
		t.Fatalf("mismatched Telegram identity reached student registration/curator assignment: registrar_calls=%d assignment_calls=%d", students.Calls, assignments.Calls)
	}
}

func TestMiniAppSessionCheckRevokesCookieWhenTelegramAccountChanges(t *testing.T) {
	const botToken = "miniapp-account-switch-test-token"
	now := time.Now().UTC()
	otherInitData := makeMiniAppInitData(botToken, `{"id":7654321,"first_name":"Другой пользователь"}`, now)
	sessions := &fakeMiniAppSessionStore{
		user:      telegramWebAppUser{ID: 1234567, FirstName: "Владелец cookie"},
		token:     strings.Repeat("B", 43),
		expiresAt: now.Add(miniAppSessionTTL),
	}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Sessions: sessions,
	})
	request := httptest.NewRequest(http.MethodGet, "https://mini.example.test/api/v1/miniapp/auth/session", nil)
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: sessions.token})
	request.Header.Set(miniAppInitDataHeader, otherInitData)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("account-switch check status=%d body=%s, want 401", response.Code, response.Body.String())
	}
	if !sessions.revoked {
		t.Fatal("previous Telegram account session was not revoked after an authenticated account switch")
	}
}

func TestMiniAppExpiredInitDataCannotCreateSessionButCanBindExistingSession(t *testing.T) {
	const botToken = "miniapp-expired-binding-test-token"
	now := time.Now().UTC()
	const telegramUserID int64 = 1234571
	expiredInitData := makeMiniAppInitData(
		botToken,
		`{"id":1234571,"first_name":"Иван"}`,
		now.Add(-miniAppMaxInitDataAge-time.Minute),
	)
	sessions := &fakeMiniAppSessionStore{
		user:      telegramWebAppUser{ID: telegramUserID, FirstName: "Иван"},
		token:     strings.Repeat("C", 43),
		expiresAt: now.Add(time.Hour),
	}
	students := &miniAppIdentityCapturingStudentRegistrar{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken:      botToken,
		Students:      students,
		Conversations: miniAppTestConversationAPI{unreadCount: 2},
		Sessions:      sessions,
	})

	exchange := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/session", nil)
	exchange.Header.Set("Origin", "https://mini.example.test")
	exchange.Header.Set(miniAppInitDataHeader, expiredInitData)
	exchangeResponse := httptest.NewRecorder()
	handler.ServeHTTP(exchangeResponse, exchange)
	if exchangeResponse.Code != http.StatusUnauthorized {
		t.Fatalf("expired initData exchange status=%d body=%s, want 401", exchangeResponse.Code, exchangeResponse.Body.String())
	}
	if sessions.replayed {
		t.Fatal("expired initData reached session creation")
	}

	request := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/registration", nil)
	request.Header.Set("Origin", "https://mini.example.test")
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: sessions.token})
	request.Header.Set(miniAppInitDataHeader, expiredInitData)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("existing-session request with expired signed identity status=%d body=%s, want 204", response.Code, response.Body.String())
	}
	if students.Calls != 1 || students.TelegramID != telegramUserID {
		t.Fatalf("existing session was not bound to the signed Telegram identity: %+v", students)
	}
}

func TestMiniAppLogoutRevokesSessionAndClearsCookie(t *testing.T) {
	const botToken = "miniapp-logout-test-token"
	initData := makeMiniAppInitData(botToken, `{"id":1234570,"first_name":"Иван"}`, time.Now().UTC())
	sessions := &fakeMiniAppSessionStore{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Sessions: sessions, CookieSecure: true,
	})

	exchange := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/session", nil)
	exchange.Header.Set("Origin", "https://mini.example.test")
	exchange.Header.Set(miniAppInitDataHeader, initData)
	exchangeResponse := httptest.NewRecorder()
	handler.ServeHTTP(exchangeResponse, exchange)
	if exchangeResponse.Code != http.StatusNoContent {
		t.Fatalf("session exchange status=%d body=%s", exchangeResponse.Code, exchangeResponse.Body.String())
	}

	var sessionCookie *http.Cookie
	for _, cookie := range exchangeResponse.Result().Cookies() {
		if cookie.Name == miniAppSessionCookieName {
			sessionCookie = cookie
			break
		}
	}
	if sessionCookie == nil {
		t.Fatal("session exchange did not issue a cookie")
	}

	crossOriginLogout := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/logout", nil)
	crossOriginLogout.Header.Set("Origin", "https://attacker.example")
	crossOriginLogout.AddCookie(sessionCookie)
	crossOriginResponse := httptest.NewRecorder()
	handler.ServeHTTP(crossOriginResponse, crossOriginLogout)
	if crossOriginResponse.Code != http.StatusForbidden {
		t.Fatalf("cross-origin logout status=%d, want 403", crossOriginResponse.Code)
	}
	if sessions.revoked {
		t.Fatal("cross-origin logout revoked the session")
	}

	logout := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/logout", nil)
	logout.Header.Set("Origin", "https://mini.example.test")
	logout.AddCookie(sessionCookie)
	logoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(logoutResponse, logout)
	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout status=%d body=%s", logoutResponse.Code, logoutResponse.Body.String())
	}
	if !sessions.revoked {
		t.Fatal("logout did not revoke the server-side session")
	}
	clearedCookie := false
	for _, cookie := range logoutResponse.Result().Cookies() {
		if cookie.Name == miniAppSessionCookieName && cookie.MaxAge < 0 {
			clearedCookie = true
			break
		}
	}
	if !clearedCookie {
		t.Fatal("logout did not clear the browser session cookie")
	}

	reuse := httptest.NewRequest(http.MethodGet, "https://mini.example.test/api/v1/miniapp/bootstrap", nil)
	reuse.AddCookie(sessionCookie)
	reuse.Header.Set(miniAppInitDataHeader, initData)
	reuseResponse := httptest.NewRecorder()
	handler.ServeHTTP(reuseResponse, reuse)
	if reuseResponse.Code != http.StatusUnauthorized {
		t.Fatalf("request with logged-out cookie status=%d, want 401; body=%s", reuseResponse.Code, reuseResponse.Body.String())
	}
}

func TestMiniAppRequestSecurityMiddlewareValidatesOriginAndFetchMetadata(t *testing.T) {
	tests := []struct {
		name           string
		method         string
		requestURL     string
		origin         []string
		fetchSite      []string
		forwardedProto []string
		wantStatus     int
	}{
		{
			name:       "same-origin GET accepted",
			method:     http.MethodGet,
			requestURL: "https://mini.example.test/api/v1/miniapp/private",
			origin:     []string{"https://mini.example.test"},
			fetchSite:  []string{"same-origin"},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "cross-origin GET rejected even when method is safe",
			method:     http.MethodGet,
			requestURL: "https://mini.example.test/api/v1/miniapp/private",
			origin:     []string{"https://attacker.example"},
			fetchSite:  []string{"cross-site"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "wrong scheme with matching host rejected",
			method:     http.MethodGet,
			requestURL: "http://mini.example.test/api/v1/miniapp/private",
			origin:     []string{"https://mini.example.test"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "cross-site Fetch Metadata rejected",
			method:     http.MethodGet,
			requestURL: "https://mini.example.test/api/v1/miniapp/private",
			fetchSite:  []string{"cross-site"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "same-site Fetch Metadata is not same-origin",
			method:     http.MethodGet,
			requestURL: "https://mini.example.test/api/v1/miniapp/private",
			fetchSite:  []string{"same-site"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "duplicate Fetch Metadata values rejected",
			method:     http.MethodGet,
			requestURL: "https://mini.example.test/api/v1/miniapp/private",
			fetchSite:  []string{"same-origin", "cross-site"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "safe GET without optional browser metadata remains supported",
			method:     http.MethodGet,
			requestURL: "https://mini.example.test/api/v1/miniapp/private",
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "POST without Origin rejected",
			method:     http.MethodPost,
			requestURL: "https://mini.example.test/api/v1/miniapp/private",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "same-origin POST accepted",
			method:     http.MethodPost,
			requestURL: "https://mini.example.test/api/v1/miniapp/private",
			origin:     []string{"https://mini.example.test"},
			fetchSite:  []string{"same-origin"},
			wantStatus: http.StatusNoContent,
		},
		{
			name:           "proxied HTTPS POST uses validated public scheme",
			method:         http.MethodPost,
			requestURL:     "http://mini.example.test/api/v1/miniapp/private",
			origin:         []string{"https://mini.example.test"},
			fetchSite:      []string{"same-origin"},
			forwardedProto: []string{"https"},
			wantStatus:     http.StatusNoContent,
		},
		{
			name:           "untrusted forwarded scheme rejected",
			method:         http.MethodPost,
			requestURL:     "http://mini.example.test/api/v1/miniapp/private",
			origin:         []string{"https://mini.example.test"},
			forwardedProto: []string{"untrusted"},
			wantStatus:     http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nextCalled := false
			handler := miniAppRequestSecurityMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusNoContent)
			}))
			request := httptest.NewRequest(tt.method, tt.requestURL, nil)
			for _, origin := range tt.origin {
				request.Header.Add("Origin", origin)
			}
			for _, fetchSite := range tt.fetchSite {
				request.Header.Add("Sec-Fetch-Site", fetchSite)
			}
			for _, scheme := range tt.forwardedProto {
				request.Header.Add("X-Forwarded-Proto", scheme)
			}

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if nextCalled != (tt.wantStatus == http.StatusNoContent) {
				t.Fatalf("downstream handler called = %v for status %d", nextCalled, recorder.Code)
			}
			if recorder.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("Mini App request security responses must not be cached")
			}
		})
	}
}

func TestMiniAppRequestSecurityMiddlewareAppliesWithoutSessionStore(t *testing.T) {
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{})
	request := httptest.NewRequest(http.MethodPost, "https://mini.example.test/api/v1/miniapp/auth/session", nil)
	request.Header.Set("Origin", "https://attacker.example")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("cross-origin request without session store status = %d, want 403; body=%s",
			recorder.Code, recorder.Body.String())
	}
}
