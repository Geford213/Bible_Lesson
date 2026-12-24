package api

// StartCourseRunCommand requests creation or restoration of a student's course run.
type StartCourseRunCommand struct {
	StudentID int64  `json:"student_id"`
	CourseID  int64  `json:"course_id"`
	Mode      string `json:"mode"`
}

// OpenCourseRunLessonCommand requests the next permitted lesson from a stored run.
type OpenCourseRunLessonCommand struct {
	StudentID   int64 `json:"student_id"`
	CourseRunID int64 `json:"course_run_id"`
	LessonID    int64 `json:"lesson_id"`
}

// CourseRun is the stable public projection of a student's course run.
// Lesson version IDs are the immutable versions selected at run creation.
type CourseRun struct {
	ID        int64             `json:"id"`
	StudentID int64             `json:"student_id"`
	CourseID  int64             `json:"course_id"`
	RunNumber int               `json:"run_number"`
	Mode      string            `json:"mode"`
	Status    string            `json:"status"`
	Lessons   []CourseRunLesson `json:"lessons"`
}

// CourseRunLesson identifies one exact lesson version in the run snapshot.
type CourseRunLesson struct {
	LessonID        int64 `json:"lesson_id"`
	LessonVersionID int64 `json:"lesson_version_id"`
	Position        int   `json:"position"`
}
