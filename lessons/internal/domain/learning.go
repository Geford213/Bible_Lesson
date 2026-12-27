package domain

import "time"

type Enrollment struct {
	ID                 int64      `json:"id"`
	StudentID          int64      `json:"student_id"`
	LessonID           int64      `json:"lesson_id"`
	LessonVersionID    int64      `json:"lesson_version_id"`
	CourseEnrollmentID *int64     `json:"course_enrollment_id,omitempty"`
	Mode               string     `json:"mode"`
	CurrentQuestionID  *int64     `json:"current_question_id,omitempty"`
	Status             string     `json:"status"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	LastActivityAt     *time.Time `json:"last_activity_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

type StartEnrollmentParams struct {
	StudentID          int64
	LessonID           int64
	LessonVersionID    int64
	CourseEnrollmentID int64
	Mode               string
}

type Progress struct {
	Enrollment         Enrollment `json:"enrollment"`
	AnsweredQuestions  int        `json:"answered_questions"`
	TotalQuestions     int        `json:"total_questions"`
	RemainingQuestions int        `json:"remaining_questions"`
	IsComplete         bool       `json:"is_complete"`
	FirstQuestionID    *int64     `json:"first_question_id,omitempty"`
	PreviousQuestionID *int64     `json:"previous_question_id,omitempty"`
	NextQuestionID     *int64     `json:"next_question_id,omitempty"`
}
