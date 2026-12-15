package httpserver

import "sync"

const (
	staffWebSocketGlobalLimit   = 300
	staffWebSocketPerStaffLimit = 3
)

// staffWebSocketLimiter bounds persistent realtime connections in this process.
// Each connection must defer its idempotent release callback.
type staffWebSocketLimiter struct {
	mu       sync.Mutex
	total    int
	byStaff  map[int64]int
	maxTotal int
	maxStaff int
}

func newStaffWebSocketLimiter() *staffWebSocketLimiter {
	return &staffWebSocketLimiter{
		byStaff:  make(map[int64]int),
		maxTotal: staffWebSocketGlobalLimit,
		maxStaff: staffWebSocketPerStaffLimit,
	}
}

func (l *staffWebSocketLimiter) Acquire(staffID int64) (func(), bool) {
	if l == nil || staffID <= 0 {
		return func() {}, false
	}
	l.mu.Lock()
	if l.total >= l.maxTotal || l.byStaff[staffID] >= l.maxStaff {
		l.mu.Unlock()
		return func() {}, false
	}
	l.total++
	l.byStaff[staffID]++
	l.mu.Unlock()

	var once sync.Once
	release := func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.total--
			l.byStaff[staffID]--
			if l.byStaff[staffID] <= 0 {
				delete(l.byStaff, staffID)
			}
		})
	}
	return release, true
}
