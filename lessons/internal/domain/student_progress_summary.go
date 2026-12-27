package domain

import "time"

// StudentProgressSummary is the Lessons-owned projection consumed by User Service
// when it enriches staff student lists. It intentionally contains no answer text.
type StudentProgressSummary struct {
	StudentID int64 `json:"student_id"`
	TotalEnrollments int `json:"total_enrollments"`
	InProgressEnrollments int `json:"in_progress_enrollments"`
	CompletedEnrollments int `json:"completed_enrollments"`
	LastLearningActivityAt *time.Time `json:"last_learning_activity_at,omitempty"`
	ActiveCourse *StudentActiveCourseSummary `json:"active_course,omitempty"`
}

type StudentActiveCourseSummary struct {
	CourseEnrollmentID int64 `json:"course_enrollment_id"`
	CourseID int64 `json:"course_id"`
	CourseTitle string `json:"course_title"`
	Mode string `json:"mode"`
	Status string `json:"status"`
	TotalLessons int `json:"total_lessons"`
	CompletedLessons int `json:"completed_lessons"`
	SubmittedAnswers int `json:"submitted_answers"`
	PendingReviews int `json:"pending_reviews"`
	NeedsRevision int `json:"needs_revision"`
	NeedsRevisionAnswers int `json:"needs_revision_answers"`
}
