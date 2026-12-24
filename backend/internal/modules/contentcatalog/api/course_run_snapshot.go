package api

// CourseRunSnapshot is the public Content Catalog projection used when a new
// course run is created. It contains only course and published lesson metadata;
// question answers and other grading materials are intentionally excluded.
type CourseRunSnapshot struct {
	CourseID    int64                     `json:"course_id"`
	CourseTitle string                    `json:"course_title"`
	Lessons     []CourseRunSnapshotLesson `json:"lessons"`
}

// CourseRunSnapshotLesson identifies the exact published lesson version that
// belongs to the course run and records the number of questions in that version.
type CourseRunSnapshotLesson struct {
	LessonID        int64  `json:"lesson_id"`
	LessonVersionID int64  `json:"lesson_version_id"`
	VersionNumber   int    `json:"version_number"`
	Position        int    `json:"position"`
	Title           string `json:"title"`
	QuestionCount   int    `json:"question_count"`
}
