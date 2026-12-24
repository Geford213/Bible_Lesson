package domain

import (
	"errors"
	"testing"
)

func validNewCourseRunParams() NewCourseRunParams {
	return NewCourseRunParams{
		ID:        10,
		StudentID: 20,
		CourseID:  30,
		RunNumber: 1,
		Mode:      CourseRunModeAI,
		Lessons: []CourseRunLesson{
			{lessonID: 101, lessonVersionID: 1001, position: 1},
			{lessonID: 102, lessonVersionID: 1002, position: 2},
		},
	}
}

func TestNewCourseRunCreatesInProgressRun(t *testing.T) {
	run, err := NewCourseRun(validNewCourseRunParams())
	if err != nil {
		t.Fatalf("create course run: %v", err)
	}
	if run.ID() != 10 || run.StudentID() != 20 || run.CourseID() != 30 ||
		run.RunNumber() != 1 || run.Mode() != CourseRunModeAI ||
		run.Status() != CourseRunStatusInProgress || run.Snapshot().Len() != 2 {
		t.Fatalf("created course run has wrong state: %+v", run)
	}
}

func TestNewCourseRunRejectsInvalidIdentityAndSelection(t *testing.T) {
	tests := []struct {
		name string
		edit func(*NewCourseRunParams)
		want error
	}{
		{"run id", func(p *NewCourseRunParams) { p.ID = 0 }, ErrInvalidIdentifier},
		{"student id", func(p *NewCourseRunParams) { p.StudentID = 0 }, ErrInvalidIdentifier},
		{"course id", func(p *NewCourseRunParams) { p.CourseID = 0 }, ErrInvalidIdentifier},
		{"run number", func(p *NewCourseRunParams) { p.RunNumber = 0 }, ErrInvalidRunNumber},
		{"mode", func(p *NewCourseRunParams) { p.Mode = "choice" }, ErrInvalidCourseRunMode},
		{"empty snapshot", func(p *NewCourseRunParams) { p.Lessons = nil }, ErrEmptyCourseRunSnapshot},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params := validNewCourseRunParams()
			test.edit(&params)
			if _, err := NewCourseRun(params); !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

func TestRestoreCourseRunRestoresPersistedModeAndStatus(t *testing.T) {
	state := CourseRunState{
		ID: 10, StudentID: 20, CourseID: 30, RunNumber: 2,
		Mode: CourseRunModeCurator, Status: CourseRunStatusPaused,
		Lessons: validNewCourseRunParams().Lessons,
	}
	run, err := RestoreCourseRun(state)
	if err != nil {
		t.Fatalf("restore course run: %v", err)
	}
	if run.Mode() != CourseRunModeCurator || run.Status() != CourseRunStatusPaused || run.RunNumber() != 2 {
		t.Fatalf("restored run did not preserve persisted values: mode=%q status=%q run_number=%d", run.Mode(), run.Status(), run.RunNumber())
	}
}

func TestRestoreCourseRunRejectsUnknownPersistedStatus(t *testing.T) {
	state := CourseRunState{
		ID: 10, StudentID: 20, CourseID: 30, RunNumber: 1,
		Mode: CourseRunModeAI, Status: "unknown",
		Lessons: validNewCourseRunParams().Lessons,
	}
	if _, err := RestoreCourseRun(state); !errors.Is(err, ErrInvalidCourseRunStatus) {
		t.Fatalf("unknown persisted status must be rejected, got %v", err)
	}
}

func TestCourseRunModeHasNoMutationSurface(t *testing.T) {
	run, err := RestoreCourseRun(CourseRunState{
		ID: 10, StudentID: 20, CourseID: 30, RunNumber: 1,
		Mode: CourseRunModeCurator, Status: CourseRunStatusInProgress,
		Lessons: validNewCourseRunParams().Lessons,
	})
	if err != nil {
		t.Fatalf("restore course run: %v", err)
	}
	// The aggregate exposes Mode as a value and deliberately has no setter.
	mode := run.Mode()
	mode = CourseRunModeAI
	if mode != CourseRunModeAI || run.Mode() != CourseRunModeCurator {
		t.Fatalf("changing a copied mode value mutated the restored run")
	}
}

func TestCourseRunCannotOpenLessonWhenRunIsNotInProgress(t *testing.T) {
	run, err := RestoreCourseRun(CourseRunState{
		ID: 10, StudentID: 20, CourseID: 30, RunNumber: 1,
		Mode: CourseRunModeAI, Status: CourseRunStatusPaused,
		Lessons: validNewCourseRunParams().Lessons,
	})
	if err != nil {
		t.Fatalf("restore course run: %v", err)
	}
	if err := run.CanOpenLesson(101, nil); !errors.Is(err, ErrCourseRunNotInProgress) {
		t.Fatalf("paused course run must not open lessons, got %v", err)
	}
}

func TestCourseRunSnapshotCannotBeMutatedThroughReturnedValue(t *testing.T) {
	run, err := NewCourseRun(validNewCourseRunParams())
	if err != nil {
		t.Fatalf("create course run: %v", err)
	}
	snapshot := run.Snapshot()
	lessons := snapshot.Lessons()
	lessons[0] = CourseRunLesson{}
	if got := run.Snapshot().Lessons()[0].LessonID(); got != 101 {
		t.Fatalf("caller mutated aggregate snapshot: first lesson id=%d", got)
	}
}
