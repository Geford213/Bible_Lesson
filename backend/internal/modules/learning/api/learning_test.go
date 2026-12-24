package api

import (
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

func TestNewLearningRequiresBothApplicationServices(t *testing.T) {
	if NewLearning(nil, nil) != nil {
		t.Fatal("facade must not be created without required use cases")
	}
	if NewLearning(&application.StartCourseRunService{}, &application.OpenCourseRunLessonService{}) == nil {
		t.Fatal("facade must be created when both use cases are supplied")
	}
}

func TestLearningAPIRejectsInvalidStartCommandBeforeApplication(t *testing.T) {
	learning := NewLearning(&application.StartCourseRunService{}, &application.OpenCourseRunLessonService{})

	_, err := learning.StartCourseRun(nil, StartCourseRunCommand{
		StudentID: 0,
		CourseID:  17,
		Mode:      "ai",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ожидалась публичная ErrInvalidInput, получено %v", err)
	}
}

func TestLearningAPIRejectsInvalidOpenLessonCommandBeforeApplication(t *testing.T) {
	learning := NewLearning(&application.StartCourseRunService{}, &application.OpenCourseRunLessonService{})

	_, err := learning.GetOpenableCourseRunLesson(nil, OpenCourseRunLessonCommand{
		StudentID:   7,
		CourseRunID: 90,
		LessonID:    0,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ожидалась публичная ErrInvalidInput, получено %v", err)
	}
}

func TestMapCourseRunExposesExactStoredSnapshot(t *testing.T) {
	studentID, _ := domain.NewStudentID(7)
	courseID, _ := domain.NewCourseID(17)
	runID, _ := domain.NewCourseRunID(701)
	runNumber, _ := domain.NewRunNumber(3)
	lessonID, _ := domain.NewLessonID(21)
	versionID, _ := domain.NewLessonVersionID(301)
	position, _ := domain.NewLessonPosition(1)
	lesson, err := domain.NewCourseRunLesson(lessonID, versionID, position)
	if err != nil {
		t.Fatal(err)
	}
	run, err := domain.NewCourseRun(domain.NewCourseRunParams{
		ID: runID, StudentID: studentID, CourseID: courseID, RunNumber: runNumber,
		Mode: domain.CourseRunModeAI, Lessons: []domain.CourseRunLesson{lesson},
	})
	if err != nil {
		t.Fatal(err)
	}

	result := mapCourseRun(run)
	if result.ID != 701 || result.StudentID != 7 || result.CourseID != 17 ||
		result.RunNumber != 3 || result.Mode != string(domain.CourseRunModeAI) ||
		result.Status != string(domain.CourseRunStatusInProgress) {
		t.Fatalf("public run DTO mapping is incorrect: %+v", result)
	}
	if len(result.Lessons) != 1 || result.Lessons[0].LessonVersionID != 301 {
		t.Fatalf("public DTO must preserve the exact lesson version: %+v", result.Lessons)
	}
}

func TestLearningAPIMapsDomainErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{name: "active course", err: domain.ErrActiveCourse, want: ErrActiveCourse},
		{name: "no curator", err: domain.ErrNoCurator, want: ErrNoCurator},
		{name: "legacy progress", err: domain.ErrLegacyProgress, want: ErrLegacyProgress},
		{name: "inactive student", err: domain.ErrStudentInactive, want: ErrStudentInactive},
		{name: "not found", err: domain.ErrNotFound, want: ErrNotFound},
		{name: "invalid state", err: domain.ErrInvalidState, want: ErrInvalidState},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := mapError(test.err); !errors.Is(got, test.want) {
				t.Fatalf("mapError(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
}
