package domain

import (
	"errors"
	"testing"
)

func TestIdentifierConstructors(t *testing.T) {
	tests := []struct {
		name string
		new  func(int64) (bool, error)
	}{
		{"course run", func(v int64) (bool, error) { id, err := NewCourseRunID(v); return id.IsValid(), err }},
		{"student", func(v int64) (bool, error) { id, err := NewStudentID(v); return id.IsValid(), err }},
		{"course", func(v int64) (bool, error) { id, err := NewCourseID(v); return id.IsValid(), err }},
		{"lesson", func(v int64) (bool, error) { id, err := NewLessonID(v); return id.IsValid(), err }},
		{"lesson version", func(v int64) (bool, error) { id, err := NewLessonVersionID(v); return id.IsValid(), err }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			valid, err := test.new(1)
			if err != nil || !valid {
				t.Fatalf("positive identifier must be valid: valid=%v err=%v", valid, err)
			}
			for _, value := range []int64{0, -1} {
				valid, err := test.new(value)
				if valid || !errors.Is(err, ErrInvalidIdentifier) {
					t.Fatalf("identifier %d must be rejected: valid=%v err=%v", value, valid, err)
				}
			}
		})
	}
}

func TestRunNumberRequiresPositiveValue(t *testing.T) {
	if got, err := NewRunNumber(1); err != nil || got != 1 {
		t.Fatalf("positive run number rejected: got=%d err=%v", got, err)
	}
	for _, value := range []int{0, -1} {
		if _, err := NewRunNumber(value); !errors.Is(err, ErrInvalidRunNumber) {
			t.Fatalf("run number %d must be rejected, got %v", value, err)
		}
	}
}

func TestLessonPositionRequiresPositiveValue(t *testing.T) {
	if got, err := NewLessonPosition(1); err != nil || got != 1 {
		t.Fatalf("positive position rejected: got=%d err=%v", got, err)
	}
	for _, value := range []int{0, -1} {
		if _, err := NewLessonPosition(value); !errors.Is(err, ErrInvalidLessonPosition) {
			t.Fatalf("position %d must be rejected, got %v", value, err)
		}
	}
}
