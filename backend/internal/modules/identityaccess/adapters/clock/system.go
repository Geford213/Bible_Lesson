package clock

import "time"

// SystemClock is the production wall-clock adapter.
type SystemClock struct{}

func (SystemClock) Now() time.Time {
	return time.Now()
}
