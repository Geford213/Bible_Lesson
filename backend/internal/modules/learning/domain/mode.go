package domain

// CourseRunMode is selected when a new course run is created and remains
// immutable for the lifetime of that run.
type CourseRunMode string

const (
	CourseRunModeAI      CourseRunMode = "ai"
	CourseRunModeCurator CourseRunMode = "curator"
)

func ParseCourseRunMode(value string) (CourseRunMode, error) {
	mode := CourseRunMode(value)
	if !mode.IsValid() {
		return "", ErrInvalidCourseRunMode
	}
	return mode, nil
}

func (mode CourseRunMode) IsValid() bool {
	return mode == CourseRunModeAI || mode == CourseRunModeCurator
}
