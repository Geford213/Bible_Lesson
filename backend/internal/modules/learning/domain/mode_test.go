package domain

import (
	"errors"
	"testing"
)

func TestParseCourseRunMode(t *testing.T) {
	for _, value := range []string{"ai", "curator"} {
		mode, err := ParseCourseRunMode(value)
		if err != nil || string(mode) != value || !mode.IsValid() {
			t.Fatalf("mode %q must be valid: mode=%q err=%v", value, mode, err)
		}
	}
	for _, value := range []string{"", "AI", "choice", "curator_only", "other"} {
		if _, err := ParseCourseRunMode(value); !errors.Is(err, ErrInvalidCourseRunMode) {
			t.Fatalf("mode %q must be rejected, got %v", value, err)
		}
	}
}
