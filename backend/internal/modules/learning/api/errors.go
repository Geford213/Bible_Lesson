package api

import (
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// Public errors are stable classifications. Callers should use errors.Is and
// must not depend on database messages or internal application implementation.
var (
	ErrInvalidInput       = errors.New("learning: invalid input")
	ErrInvalidState       = errors.New("learning: operation is invalid in the current state")
	ErrNotFound           = errors.New("learning: resource not found")
	ErrActiveCourse       = errors.New("learning: another course run is already active")
	ErrNoCurator          = errors.New("learning: no curator is available for this course run")
	ErrLegacyProgress     = errors.New("learning: legacy progress must be reconciled before starting a course")
	ErrStudentInactive    = errors.New("learning: student account is not active")
	ErrConflict           = errors.New("learning: state changed concurrently")
	ErrNoNextQuestion     = errors.New("learning: no next question")
	ErrNoPreviousQuestion = errors.New("learning: no previous question")
)

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrInvalidIdentifier),
		errors.Is(err, domain.ErrInvalidInput),
		errors.Is(err, domain.ErrInvalidCourseRunMode):
		return ErrInvalidInput
	case errors.Is(err, domain.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, domain.ErrConflict):
		return ErrConflict
	case errors.Is(err, domain.ErrNoNextQuestion):
		return ErrNoNextQuestion
	case errors.Is(err, domain.ErrNoPreviousQuestion):
		return ErrNoPreviousQuestion
	case errors.Is(err, domain.ErrActiveCourse):
		return ErrActiveCourse
	case errors.Is(err, domain.ErrNoCurator):
		return ErrNoCurator
	case errors.Is(err, domain.ErrLegacyProgress):
		return ErrLegacyProgress
	case errors.Is(err, domain.ErrStudentInactive):
		return ErrStudentInactive
	case errors.Is(err, domain.ErrInvalidState),
		errors.Is(err, domain.ErrInvalidCourseRunStatus),
		errors.Is(err, domain.ErrInvalidLessonRunStatus),
		errors.Is(err, domain.ErrInvalidCourseModePolicy),
		errors.Is(err, domain.ErrEmptyCourseRunSnapshot),
		errors.Is(err, domain.ErrDuplicateSnapshotLesson),
		errors.Is(err, domain.ErrDuplicateSnapshotVersion),
		errors.Is(err, domain.ErrDuplicateSnapshotPosition),
		errors.Is(err, domain.ErrLessonNotInSnapshot),
		errors.Is(err, domain.ErrPreviousLessonIncomplete),
		errors.Is(err, domain.ErrCourseRunNotInProgress):
		return ErrInvalidState
	case errors.Is(err, domain.ErrInvalidRunNumber),
		errors.Is(err, domain.ErrInvalidLessonPosition):
		return ErrInvalidInput
	default:
		return err
	}
}
