package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestStaffSensitiveActionLimiterAppliesActionAndGlobalBuckets(t *testing.T) {
	now := time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC)
	limiter := newStaffSensitiveActionLimiterWithClock(func() time.Time { return now })

	for i := 0; i < staffSensitiveActionPolicies[staffActionCredentialReset].burst; i++ {
		if wait, allowed, err := limiter.Allow(context.Background(), 71, staffActionCredentialReset); err != nil || !allowed || wait != 0 {
			t.Fatalf("credential reset %d: allowed=%v wait=%s err=%v", i+1, allowed, wait, err)
		}
	}
	if wait, allowed, err := limiter.Allow(context.Background(), 71, staffActionCredentialReset); err != nil || allowed || wait <= 0 {
		t.Fatalf("credential reset beyond burst: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if wait, allowed, err := limiter.Allow(context.Background(), 72, staffActionCredentialReset); err != nil || !allowed || wait != 0 {
		t.Fatalf("different staff account should have an independent bucket: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if wait, allowed, err := limiter.Allow(context.Background(), 71, staffActionAccessControl); err != nil || !allowed || wait != 0 {
		t.Fatalf("separate action category should have its own bucket: allowed=%v wait=%s err=%v", allowed, wait, err)
	}

	now = now.Add(staffSensitiveActionPolicies[staffActionCredentialReset].refillPeriod)
	if wait, allowed, err := limiter.Allow(context.Background(), 71, staffActionCredentialReset); err != nil || !allowed || wait != 0 {
		t.Fatalf("credential reset after refill: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
}

func TestStaffSensitiveActionLimiterEnforcesGlobalStaffBudgetAcrossCategories(t *testing.T) {
	limiter := newStaffSensitiveActionLimiter()
	ctx := context.Background()

	for i := 0; i < staffSensitiveActionPolicies[staffActionContentWrite].burst; i++ {
		if _, allowed, err := limiter.Allow(ctx, 81, staffActionContentWrite); err != nil || !allowed {
			t.Fatalf("content write %d: allowed=%v err=%v", i+1, allowed, err)
		}
	}
	for i := 0; i < staffSensitiveActionGlobalBurst-staffSensitiveActionPolicies[staffActionContentWrite].burst; i++ {
		if _, allowed, err := limiter.Allow(ctx, 81, staffActionStudentData); err != nil || !allowed {
			t.Fatalf("student data update %d: allowed=%v err=%v", i+1, allowed, err)
		}
	}
	if wait, allowed, err := limiter.Allow(ctx, 81, staffActionStudentData); err != nil || allowed || wait <= 0 {
		t.Fatalf("global budget should be exhausted across action categories: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
}

func TestStaffSensitiveActionLimiterIsAtomicUnderConcurrency(t *testing.T) {
	limiter := newStaffSensitiveActionLimiter()
	var allowedCount atomic.Int64
	var rejectedCount atomic.Int64
	var workers sync.WaitGroup

	for i := 0; i < 100; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			_, allowed, err := limiter.Allow(context.Background(), 91, staffActionCredentialReset)
			if err != nil {
				t.Errorf("Allow() error = %v", err)
				return
			}
			if allowed {
				allowedCount.Add(1)
			} else {
				rejectedCount.Add(1)
			}
		}()
	}
	workers.Wait()

	if got := allowedCount.Load(); got != int64(staffSensitiveActionPolicies[staffActionCredentialReset].burst) {
		t.Fatalf("allowed concurrent actions = %d, want %d", got, staffSensitiveActionPolicies[staffActionCredentialReset].burst)
	}
	if got := rejectedCount.Load(); got != 100-int64(staffSensitiveActionPolicies[staffActionCredentialReset].burst) {
		t.Fatalf("rejected concurrent actions = %d", got)
	}
}

func TestStaffSensitiveActionLimiterRejectsUnknownActionsAndInvalidStaff(t *testing.T) {
	limiter := newStaffSensitiveActionLimiter()
	if _, allowed, err := limiter.Allow(context.Background(), 1, "client-controlled-action"); err == nil || allowed {
		t.Fatalf("unknown action must fail closed: allowed=%v err=%v", allowed, err)
	}
	if _, allowed, err := limiter.Allow(context.Background(), 0, staffActionAccessControl); err == nil || allowed {
		t.Fatalf("invalid staff ID must fail closed: allowed=%v err=%v", allowed, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, allowed, err := limiter.Allow(ctx, 1, staffActionAccessControl); err == nil || allowed {
		t.Fatalf("cancelled context must fail closed: allowed=%v err=%v", allowed, err)
	}
}

func TestStaffSensitiveActionMiddlewareReturnsRetryAfter(t *testing.T) {
	limiter := newStaffSensitiveActionLimiter()
	h := handlers{staffActionLimiter: limiter, logger: testLogger()}
	identity := domain.StaffSessionIdentity{StaffID: 101, Email: "admin@example.test"}
	var called atomic.Int64
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	handler := h.staffSensitiveActionMiddleware(staffActionCredentialReset, next)

	for i := 0; i < staffSensitiveActionPolicies[staffActionCredentialReset].burst; i++ {
		request := httptest.NewRequest(http.MethodPost, "/sensitive", nil)
		request = request.WithContext(context.WithValue(request.Context(), staffSessionContextKey{}, identity))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("request %d status = %d, want %d", i+1, recorder.Code, http.StatusNoContent)
		}
	}
	request := httptest.NewRequest(http.MethodPost, "/sensitive", nil)
	request = request.WithContext(context.WithValue(request.Context(), staffSessionContextKey{}, identity))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("limited status = %d, want %d", recorder.Code, http.StatusTooManyRequests)
	}
	if recorder.Header().Get("Retry-After") == "" {
		t.Fatal("limited response must include Retry-After")
	}
	if got := called.Load(); got != int64(staffSensitiveActionPolicies[staffActionCredentialReset].burst) {
		t.Fatalf("next handler calls = %d, want %d", got, staffSensitiveActionPolicies[staffActionCredentialReset].burst)
	}
}

func TestStaffSensitiveActionMiddlewareRequiresAuthenticatedIdentity(t *testing.T) {
	h := handlers{staffActionLimiter: newStaffSensitiveActionLimiter(), logger: testLogger()}
	called := false
	handler := h.staffSensitiveActionMiddleware(staffActionAccessControl, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/sensitive", nil))
	if recorder.Code != http.StatusUnauthorized || called {
		t.Fatalf("status=%d called=%v; want unauthorized without handler execution", recorder.Code, called)
	}
}
