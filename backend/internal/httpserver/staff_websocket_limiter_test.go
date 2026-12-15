package httpserver

import "testing"

func TestStaffWebSocketLimiterEnforcesPerStaffAndGlobalLimits(t *testing.T) {
	limiter := newStaffWebSocketLimiter()
	limiter.maxTotal = 4
	limiter.maxStaff = 2

	releaseA1, ok := limiter.Acquire(10)
	if !ok {
		t.Fatal("first connection should be allowed")
	}
	releaseA2, ok := limiter.Acquire(10)
	if !ok {
		t.Fatal("second connection should be allowed")
	}
	if _, ok := limiter.Acquire(10); ok {
		t.Fatal("third connection for same staff should be blocked")
	}
	releaseB, ok := limiter.Acquire(20)
	if !ok {
		t.Fatal("another staff member should be allowed")
	}
	releaseC, ok := limiter.Acquire(30)
	if !ok {
		t.Fatal("global limit should permit fourth connection")
	}
	if _, ok := limiter.Acquire(40); ok {
		t.Fatal("connection above global limit should be blocked")
	}
	releaseA1()
	releaseA1()
	releaseA2()
	releaseB()
	releaseC()
	if limiter.total != 0 || len(limiter.byStaff) != 0 {
		t.Fatalf("connection counters did not return to zero: total=%d byStaff=%v", limiter.total, limiter.byStaff)
	}
}
