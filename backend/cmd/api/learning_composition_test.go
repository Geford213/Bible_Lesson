package main

import (
	"context"
	"errors"
	"testing"

	legacyDomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	learningapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/api"
	learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	learningports "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

func TestLegacyCourseCoordinatorBoundaryFailsClosed(t *testing.T) {
	_, err := (legacyCourseCoordinatorBoundary{}).EnsureCourseCoordinator(context.Background(), learningdomain.StudentID(42))
	if !errors.Is(err, learningdomain.ErrNoCurator) {
		t.Fatalf("temporary coordinator boundary must fail closed, got %v", err)
	}
}

func TestMapLearningAPIErrorPreservesLegacyCategories(t *testing.T) {
	tests := []struct {
		name   string
		apiErr error
		want   error
	}{
		{name: "invalid input", apiErr: learningapi.ErrInvalidInput, want: legacyDomain.ErrInvalidInput},
		{name: "conflict", apiErr: learningapi.ErrConflict, want: legacyDomain.ErrConflict},
		{name: "no next question", apiErr: learningapi.ErrNoNextQuestion, want: legacyDomain.ErrNoNextQuestion},
		{name: "no previous question", apiErr: learningapi.ErrNoPreviousQuestion, want: legacyDomain.ErrNoPreviousQuestion},
		{name: "invalid state", apiErr: learningapi.ErrInvalidState, want: legacyDomain.ErrInvalidState},
		{name: "not found", apiErr: learningapi.ErrNotFound, want: legacyDomain.ErrNotFound},
		{name: "active course", apiErr: learningapi.ErrActiveCourse, want: legacyDomain.ErrActiveCourse},
		{name: "no curator", apiErr: learningapi.ErrNoCurator, want: legacyDomain.ErrNoCurator},
		{name: "legacy progress", apiErr: learningapi.ErrLegacyProgress, want: legacyDomain.ErrLegacyProgress},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := mapLearningAPIError(test.apiErr); !errors.Is(got, test.want) {
				t.Fatalf("mapped error = %v, want category %v", got, test.want)
			}
		})
	}
}

func TestProductionLearningAdapterRejectsIncompleteDependencies(t *testing.T) {
	if got := newProductionLearningAdapter(nil, nil, nil, nil); got != nil {
		t.Fatalf("incomplete adapter must not be constructed: %+v", got)
	}
}

var _ learningports.CourseCoordinatorAssigner = legacyCourseCoordinatorBoundary{}
