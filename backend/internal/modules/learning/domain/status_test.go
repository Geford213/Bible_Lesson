package domain

import (
	"errors"
	"testing"
)

func TestParseCourseRunStatus(t *testing.T) {
	valid := []CourseRunStatus{
		CourseRunStatusAwaitingCurator,
		CourseRunStatusInProgress,
		CourseRunStatusPaused,
		CourseRunStatusCompleted,
		CourseRunStatusCancelled,
		CourseRunStatusSuperseded,
	}
	for _, expected := range valid {
		got, err := ParseCourseRunStatus(string(expected))
		if err != nil || got != expected || !got.IsValid() {
			t.Fatalf("status %q must be valid: got=%q err=%v", expected, got, err)
		}
	}
	for _, value := range []string{"", "pending", "active", "cancel"} {
		if _, err := ParseCourseRunStatus(value); !errors.Is(err, ErrInvalidCourseRunStatus) {
			t.Fatalf("status %q must be rejected, got %v", value, err)
		}
	}
}

func TestCourseRunStatusActiveMatchesPersistedActiveSet(t *testing.T) {
	active := []CourseRunStatus{
		CourseRunStatusAwaitingCurator,
		CourseRunStatusInProgress,
		CourseRunStatusPaused,
	}
	for _, status := range active {
		if !status.IsActive() {
			t.Errorf("%q must be active", status)
		}
	}
	inactive := []CourseRunStatus{
		CourseRunStatusCompleted,
		CourseRunStatusCancelled,
		CourseRunStatusSuperseded,
	}
	for _, status := range inactive {
		if status.IsActive() {
			t.Errorf("%q must not be active", status)
		}
	}
}

func TestParseCourseRunLessonStatus(t *testing.T) {
	valid := []CourseRunLessonStatus{
		CourseRunLessonStatusNotStarted,
		CourseRunLessonStatusInProgress,
		CourseRunLessonStatusPaused,
		CourseRunLessonStatusCompleted,
		CourseRunLessonStatusCancelled,
	}
	for _, expected := range valid {
		got, err := ParseCourseRunLessonStatus(string(expected))
		if err != nil || got != expected || !got.IsValid() {
			t.Fatalf("lesson status %q must be valid: got=%q err=%v", expected, got, err)
		}
	}
	for _, value := range []string{"", "awaiting_curator", "superseded", "done"} {
		if _, err := ParseCourseRunLessonStatus(value); !errors.Is(err, ErrInvalidLessonRunStatus) {
			t.Fatalf("lesson status %q must be rejected, got %v", value, err)
		}
	}
}
