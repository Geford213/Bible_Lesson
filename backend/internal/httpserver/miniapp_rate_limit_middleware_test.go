package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type fakeMiniAppRequestRateLimiter struct {
	allowed    bool
	retryAfter time.Duration
	calls      int
	userID     int64
	scope      string
	limit      int
	window     time.Duration
	err        error
}

func (l *fakeMiniAppRequestRateLimiter) Allow(
	_ context.Context,
	userID int64,
	scope string,
	limit int,
	window time.Duration,
) (bool, time.Duration, error) {
	l.calls++
	l.userID, l.scope, l.limit, l.window = userID, scope, limit, window
	return l.allowed, l.retryAfter, l.err
}

func TestMiniAppRequestRateLimitMiddlewareUsesVerifiedTelegramUser(t *testing.T) {
	const botToken = "bot-test-token"
	now := time.Now().UTC()
	initData := makeMiniAppInitData(botToken, `{"id":123456,"first_name":"Иван"}`, now)
	limiter := &fakeMiniAppRequestRateLimiter{allowed: true}
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusNoContent)
	})
	handler := NewMiniAppRequestRateLimitMiddleware(next, botToken, limiter)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/miniapp/conversation/unread", nil)
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent || !nextCalled {
		t.Fatalf("allowed request did not reach handler: status=%d", response.Code)
	}
	if limiter.calls != 1 || limiter.userID != 123456 || limiter.scope != "read" ||
		limiter.limit != miniAppReadLimitPerMinute || limiter.window != time.Minute {
		t.Fatalf("unexpected limiter call: %+v", limiter)
	}
}

func TestMiniAppRequestRateLimitMiddlewareRejectsExceededUserLimit(t *testing.T) {
	const botToken = "bot-test-token"
	now := time.Now().UTC()
	initData := makeMiniAppInitData(botToken, `{"id":654321,"first_name":"Пётр"}`, now)
	limiter := &fakeMiniAppRequestRateLimiter{allowed: false, retryAfter: 37 * time.Second}
	nextCalled := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalled = true
	})
	handler := NewMiniAppRequestRateLimitMiddleware(next, botToken, limiter)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/miniapp/conversation/messages", nil)
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusTooManyRequests || nextCalled {
		t.Fatalf("limited request reached handler or returned wrong status: status=%d", response.Code)
	}
	if response.Header().Get("Retry-After") != "37" {
		t.Fatalf("Retry-After = %q, want 37", response.Header().Get("Retry-After"))
	}
	if limiter.userID != 654321 || limiter.scope != "conversation-write" ||
		limiter.limit != miniAppConversationWriteLimitMinute {
		t.Fatalf("unexpected limit key/policy: %+v", limiter)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("rate-limit response must not be cached")
	}
}

func TestMiniAppRequestRateLimitMiddlewareDoesNotTrustClientSuppliedTelegramID(t *testing.T) {
	const botToken = "bot-test-token"
	now := time.Now().UTC()
	initData := makeMiniAppInitData(botToken, `{"id":123456,"first_name":"Иван"}`, now)
	limiter := &fakeMiniAppRequestRateLimiter{allowed: true}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/miniapp/bootstrap?telegram_id=999999", nil)
	request.Header.Set(miniAppInitDataHeader, initData)
	request.Header.Set("X-Telegram-User-ID", "999999")
	response := httptest.NewRecorder()
	handler := NewMiniAppRequestRateLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), botToken, limiter)

	handler.ServeHTTP(response, request)

	if limiter.userID != 123456 {
		t.Fatalf("limiter used client-provided ID: got %d want verified ID 123456", limiter.userID)
	}
}

func TestMiniAppRequestRateLimitMiddlewareFailsClosedWhenLimiterMissing(t *testing.T) {
	const botToken = "bot-test-token"
	now := time.Now().UTC()
	initData := makeMiniAppInitData(botToken, `{"id":123456,"first_name":"Иван"}`, now)
	nextCalled := false
	handler := NewMiniAppRequestRateLimitMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalled = true
	}), botToken, nil)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/miniapp/bootstrap", nil)
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable || nextCalled {
		t.Fatalf("missing limiter must fail closed: status=%d nextCalled=%v", response.Code, nextCalled)
	}
}

func TestMiniAppRequestRateLimitMiddlewareFailsClosedWhenRedisErrors(t *testing.T) {
	const botToken = "bot-test-token"
	now := time.Now().UTC()
	initData := makeMiniAppInitData(botToken, `{"id":123456,"first_name":"Иван"}`, now)
	limiter := &fakeMiniAppRequestRateLimiter{err: errors.New("Redis unavailable")}
	nextCalled := false
	handler := NewMiniAppRequestRateLimitMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalled = true
	}), botToken, limiter)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/miniapp/bootstrap", nil)
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable || nextCalled {
		t.Fatalf("Redis failure must fail closed: status=%d nextCalled=%v", response.Code, nextCalled)
	}
}

func TestMiniAppRatePolicySeparatesReadsAndWrites(t *testing.T) {
	if scope, limit := miniAppRatePolicy(http.MethodGet, "/api/v1/miniapp/bootstrap"); scope != "read" || limit != 120 {
		t.Fatalf("GET policy = %q/%d, want read/120", scope, limit)
	}
	if scope, limit := miniAppRatePolicy(http.MethodPost, "/api/v1/miniapp/lesson-enrollments/1/questions/1/answer"); scope != "write" || limit != 30 {
		t.Fatalf("answer policy = %q/%d, want write/30", scope, limit)
	}
	if scope, limit := miniAppRatePolicy(http.MethodPost, "/api/v1/miniapp/conversation/messages"); scope != "conversation-write" || limit != 10 {
		t.Fatalf("conversation policy = %q/%d, want conversation-write/10", scope, limit)
	}
}

func TestMiniAppRequestRateLimitMiddlewareUsesExchangedSessionIdentity(t *testing.T) {
	limiter := &fakeMiniAppRequestRateLimiter{allowed: true}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := NewMiniAppRequestRateLimitMiddleware(next, "unused", limiter)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/miniapp/conversation/messages", nil)
	identity := MiniAppSessionIdentity{
		User:      telegramWebAppUser{ID: 7654321},
		ExpiresAt: time.Now().Add(time.Hour),
	}
	request = request.WithContext(context.WithValue(request.Context(), miniAppSessionContextKey{}, identity))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if limiter.calls != 1 || limiter.userID != identity.User.ID ||
		limiter.scope != "conversation-write" || limiter.limit != miniAppConversationWriteLimitMinute {
		t.Fatalf("rate limiter did not use authenticated session identity: %+v", limiter)
	}
}

func TestMiniAppSessionExchangeHasStrictRatePolicy(t *testing.T) {
	scope, limit := miniAppRatePolicy(http.MethodPost, "/api/v1/miniapp/auth/session")
	if scope != "session-exchange" || limit != 5 {
		t.Fatalf("exchange policy = %q/%d, want session-exchange/5", scope, limit)
	}
}
