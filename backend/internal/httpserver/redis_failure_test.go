package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/redis/go-redis/v9"
)

type failedPingLoginLimiter struct {
	StaffLoginRateLimiter
	err error
}

func (l *failedPingLoginLimiter) Ping(context.Context) error { return l.err }

type failedStaffActionLimiter struct {
	err error
}

func (l *failedStaffActionLimiter) Ping(context.Context) error { return l.err }

func (l *failedStaffActionLimiter) Allow(context.Context, int64, string) (time.Duration, bool, error) {
	return 0, false, l.err
}

func TestReadinessReturnsUnavailableWhenEitherRedisLimiterIsDown(t *testing.T) {
	redisErr := errors.New("Redis connection refused")
	tests := []struct {
		name          string
		loginLimiter  StaffLoginRateLimiter
		actionLimiter StaffSensitiveActionRateLimiter
	}{
		{
			name: "login limiter unavailable",
			loginLimiter: &failedPingLoginLimiter{
				StaffLoginRateLimiter: newStaffLoginLimiter(), err: redisErr,
			},
			actionLimiter: newStaffSensitiveActionLimiter(),
		},
		{
			name:          "sensitive action limiter unavailable",
			loginLimiter:  newStaffLoginLimiter(),
			actionLimiter: &failedStaffActionLimiter{err: redisErr},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := handlers{
				database: fakePinger{}, loginLimiter: test.loginLimiter,
				staffActionLimiter: test.actionLimiter, logger: testLogger(),
			}
			recorder := httptest.NewRecorder()
			h.ready(recorder, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
			if recorder.Code != http.StatusServiceUnavailable {
				t.Fatalf("readiness status = %d, want 503; body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestStaffSensitiveActionMiddlewareFailsClosedWhenRedisIsDown(t *testing.T) {
	h := handlers{
		staffActionLimiter: &failedStaffActionLimiter{err: errors.New("Redis unavailable")},
		logger:             testLogger(),
	}
	identity := domain.StaffSessionIdentity{StaffID: 77, Email: "staff@example.test"}
	nextCalled := false
	handler := h.staffSensitiveActionMiddleware(staffActionCredentialReset, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalled = true
	}))
	request := httptest.NewRequest(http.MethodPost, "/sensitive", nil)
	request = request.WithContext(context.WithValue(request.Context(), staffSessionContextKey{}, identity))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable || nextCalled {
		t.Fatalf("Redis failure was not fail-closed: status=%d nextCalled=%v", recorder.Code, nextCalled)
	}
}

func TestRedisLimitersReturnErrorsWhenRedisIsUnavailable(t *testing.T) {
	client := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", MaxRetries: -1, PoolSize: 1,
		DialTimeout:  100 * time.Millisecond,
		ReadTimeout:  100 * time.Millisecond,
		WriteTimeout: 100 * time.Millisecond,
		PoolTimeout:  100 * time.Millisecond,
	})
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if _, _, _, err := NewRedisStaffLoginLimiter(client).Begin(ctx, "127.0.0.1", "staff@example.test"); err == nil {
		t.Fatal("login limiter must return an error when Redis is unavailable")
	}
	if _, _, err := NewRedisMiniAppRequestRateLimiter(client).Allow(ctx, 12345, "read", 120, time.Minute); err == nil {
		t.Fatal("Mini App limiter must return an error when Redis is unavailable")
	}
	if _, _, err := NewRedisStaffSensitiveActionLimiter(client).Allow(ctx, 12345, staffActionCredentialReset); err == nil {
		t.Fatal("sensitive-action limiter must return an error when Redis is unavailable")
	}
}
