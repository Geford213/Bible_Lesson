package domain

// CourseRunStatus values match the persisted course_enrollments lifecycle.
type CourseRunStatus string

const (
	CourseRunStatusAwaitingCurator CourseRunStatus = "awaiting_curator"
	CourseRunStatusInProgress      CourseRunStatus = "in_progress"
	CourseRunStatusPaused          CourseRunStatus = "paused"
	CourseRunStatusCompleted       CourseRunStatus = "completed"
	CourseRunStatusCancelled       CourseRunStatus = "cancelled"
	CourseRunStatusSuperseded      CourseRunStatus = "superseded"
)

func ParseCourseRunStatus(value string) (CourseRunStatus, error) {
	status := CourseRunStatus(value)
	if !status.IsValid() {
		return "", ErrInvalidCourseRunStatus
	}
	return status, nil
}

func (status CourseRunStatus) IsValid() bool {
	switch status {
	case CourseRunStatusAwaitingCurator,
		CourseRunStatusInProgress,
		CourseRunStatusPaused,
		CourseRunStatusCompleted,
		CourseRunStatusCancelled,
		CourseRunStatusSuperseded:
		return true
	default:
		return false
	}
}

// IsActive reports the states covered by the database's one-active-run rule.
func (status CourseRunStatus) IsActive() bool {
	switch status {
	case CourseRunStatusAwaitingCurator, CourseRunStatusInProgress, CourseRunStatusPaused:
		return true
	default:
		return false
	}
}

// CourseRunLessonStatus values match the persisted lesson_enrollments lifecycle.
type CourseRunLessonStatus string

const (
	CourseRunLessonStatusNotStarted CourseRunLessonStatus = "not_started"
	CourseRunLessonStatusInProgress CourseRunLessonStatus = "in_progress"
	CourseRunLessonStatusPaused     CourseRunLessonStatus = "paused"
	CourseRunLessonStatusCompleted  CourseRunLessonStatus = "completed"
	CourseRunLessonStatusCancelled  CourseRunLessonStatus = "cancelled"
)

func ParseCourseRunLessonStatus(value string) (CourseRunLessonStatus, error) {
	status := CourseRunLessonStatus(value)
	if !status.IsValid() {
		return "", ErrInvalidLessonRunStatus
	}
	return status, nil
}

func (status CourseRunLessonStatus) IsValid() bool {
	switch status {
	case CourseRunLessonStatusNotStarted,
		CourseRunLessonStatusInProgress,
		CourseRunLessonStatusPaused,
		CourseRunLessonStatusCompleted,
		CourseRunLessonStatusCancelled:
		return true
	default:
		return false
	}
}
