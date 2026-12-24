package domain

import "errors"

var (
	ErrInvalidIdentifier         = errors.New("learning: identifier must be positive")
	ErrInvalidRunNumber          = errors.New("learning: course run number must be positive")
	ErrInvalidLessonPosition     = errors.New("learning: lesson position must be positive")
	ErrInvalidCourseRunMode      = errors.New("learning: invalid course run mode")
	ErrInvalidCourseRunStatus    = errors.New("learning: invalid course run status")
	ErrInvalidLessonRunStatus    = errors.New("learning: invalid lesson run status")
	ErrInvalidCourseModePolicy   = errors.New("learning: invalid course mode policy")
	ErrEmptyCourseRunSnapshot    = errors.New("learning: course run snapshot must not be empty")
	ErrDuplicateSnapshotLesson   = errors.New("learning: duplicate lesson in course run snapshot")
	ErrDuplicateSnapshotVersion  = errors.New("learning: duplicate lesson version in course run snapshot")
	ErrDuplicateSnapshotPosition = errors.New("learning: duplicate position in course run snapshot")
	ErrLessonNotInSnapshot       = errors.New("learning: lesson is not part of this course run snapshot")
	ErrPreviousLessonIncomplete  = errors.New("learning: previous course run lessons are not completed")
	ErrCourseRunNotInProgress    = errors.New("learning: course run is not in progress")
	ErrNotFound                  = errors.New("learning: resource not found")
	ErrInvalidState              = errors.New("learning: operation is not valid in the current state")
	ErrInvalidInput              = errors.New("learning: input is invalid")
	ErrConflict                   = errors.New("learning: concurrent state changed")
	ErrActiveCourse              = errors.New("learning: student already has an unfinished course run")
	ErrNoCurator                 = errors.New("learning: no active curator is assigned to the student")
	ErrLegacyProgress            = errors.New("learning: ambiguous legacy lesson progress exists")
	ErrStudentInactive           = errors.New("learning: student account is not active")
)
