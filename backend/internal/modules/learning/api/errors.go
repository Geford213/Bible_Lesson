package api

import (
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// The public API exposes a stable error vocabulary. Callers should classify
// failures with errors.Is and must not depend on application/database messages.
var (
	ErrInvalidInput   = errors.New("learning: invalid input")
	ErrInvalidState   = errors.New("learning: operation is invalid in the current state")
	ErrActiveCourse   = errors.New("learning: another course run is already active")
	ErrLegacyProgress = errors.New("learning: legacy lesson progress must be reconciled before starting a course")
	ErrNoCurator      = errors.New("learning: no curator is available for this course run")
)

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, application.ErrActiveCourse):
		return ErrActiveCourse
	case errors.Is(err, application.ErrLegacyProgress):
		return ErrLegacyProgress
	case errors.Is(err, application.ErrNoCurator):
		return ErrNoCurator
	case errors.Is(err, application.ErrInvalidPublishedCourseSnapshot),
		errors.Is(err, application.ErrInvalidCourseRunStartState),
		errors.Is(err, application.ErrMissingDependency),
		errors.Is(err, domain.ErrInvalidCourseRunStatus),
		errors.Is(err, domain.ErrInvalidLessonRunStatus),
		errors.Is(err, domain.ErrEmptyCourseRunSnapshot),
		errors.Is(err, domain.ErrDuplicateSnapshotLesson),
		errors.Is(err, domain.ErrDuplicateSnapshotVersion),
		errors.Is(err, domain.ErrDuplicateSnapshotPosition),
		errors.Is(err, domain.ErrLessonNotInSnapshot),
		errors.Is(err, domain.ErrPreviousLessonIncomplete),
		errors.Is(err, domain.ErrCourseRunNotInProgress),
		errors.Is(err, domain.ErrCourseRunNotAwaitingCoordinator):
		return ErrInvalidState
	case errors.Is(err, domain.ErrInvalidIdentifier),
		errors.Is(err, domain.ErrInvalidRunNumber),
		errors.Is(err, domain.ErrInvalidLessonPosition),
		errors.Is(err, domain.ErrInvalidCourseRunMode):
		return ErrInvalidInput
	default:
		return err
	}
}
