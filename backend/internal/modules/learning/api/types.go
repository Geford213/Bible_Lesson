package api

// StartCourseRunCommand requests creation or restoration of a student's course
// run. Mode is used only when no active, paused, or restorable run exists.
type StartCourseRunCommand struct {
	StudentID int64
	CourseID  int64
	Mode      string
}

// CourseRun is the stable Learning module projection of a student's course run.
// It contains the immutable curriculum snapshot but never exposes persistence
// models or mutable repository state.
type CourseRun struct {
	ID        int64             `json:"id"`
	StudentID int64             `json:"student_id"`
	CourseID  int64             `json:"course_id"`
	RunNumber int               `json:"run_number"`
	Mode      string            `json:"mode"`
	Status    string            `json:"status"`
	Lessons   []CourseRunLesson `json:"lessons"`
}

// CourseRunLesson identifies the exact lesson version captured by a course run.
type CourseRunLesson struct {
	LessonID        int64 `json:"lesson_id"`
	LessonVersionID int64 `json:"lesson_version_id"`
	Position        int   `json:"position"`
}
