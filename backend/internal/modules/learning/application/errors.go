package application

import "errors"

var (
	ErrMissingDependency                 = errors.New("learning: StartCourseRun dependency is required")
	ErrActiveCourse                      = errors.New("learning: another course run is already active")
	ErrLegacyProgress                    = errors.New("learning: unmapped legacy lesson progress prevents starting a course")
	ErrNoCurator                         = errors.New("learning: no curator is available for this course run")
	ErrInvalidPublishedCourseSnapshot    = errors.New("learning: published course snapshot is incomplete or inconsistent")
	ErrInvalidCourseRunStartState        = errors.New("learning: persisted course-run start state is inconsistent")
)
