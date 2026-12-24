package domain

import (
	"errors"
	"time"
)

var (
	ErrInvalidInput = errors.New("mentorship: invalid input")
	ErrInvalidState = errors.New("mentorship: invalid state")
	ErrNotFound     = errors.New("mentorship: not found")
	ErrConflict     = errors.New("mentorship: conflict")
	ErrNoCurator    = errors.New("mentorship: no active curator is available")
)

type Coordinator struct{ StaffID int64 }
type ReviewCommand struct {
	CuratorStaffID int64
	AttemptID      int64
	Decision       string
	Feedback       string
}
type Review struct {
	ID              int64     `json:"id"`
	AnswerAttemptID int64     `json:"answer_attempt_id"`
	CuratorStaffID  int64     `json:"curator_staff_id"`
	Decision        string    `json:"decision"`
	Feedback        string    `json:"feedback"`
	ReviewedAt      time.Time `json:"reviewed_at"`
	Replayed        bool      `json:"replayed,omitempty"`
}
type AnswerAttempt struct {
	ID                int64      `json:"id"`
	AnswerID          int64      `json:"answer_id"`
	SubmittedAnswer   string     `json:"submitted_answer"`
	ProcessingStatus  string     `json:"processing_status"`
	EvaluationResult  *string    `json:"evaluation_result,omitempty"`
	Explanation       *string    `json:"explanation,omitempty"`
	MissingPoints     []string   `json:"missing_points"`
	SelectedOptionIDs []int64    `json:"selected_option_ids"`
	CreatedAt         time.Time  `json:"created_at"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
}
type CuratorAnswer struct {
	QuestionID          int64           `json:"question_id"`
	QuestionNumber      int             `json:"question_number"`
	Prompt              string          `json:"prompt"`
	AnswerType          string          `json:"answer_type"`
	ExpectedAnswer      string          `json:"expected_answer"`
	CorrectOptions      []string        `json:"correct_options"`
	AttemptID           *int64          `json:"attempt_id,omitempty"`
	SubmittedAnswer     string          `json:"submitted_answer"`
	SelectedOptionIDs   []int64         `json:"selected_option_ids"`
	ProcessingStatus    string          `json:"processing_status"`
	ReviewDecision      *string         `json:"review_decision,omitempty"`
	ReviewFeedback      *string         `json:"review_feedback,omitempty"`
	ReviewStatus        string          `json:"review_status"`
	ReviewedAt          *time.Time      `json:"reviewed_at,omitempty"`
	ReviewerStaffID     *int64          `json:"reviewer_staff_id,omitempty"`
	ReviewerDisplayName *string         `json:"reviewer_display_name,omitempty"`
	SubmittedAt         *time.Time      `json:"submitted_at,omitempty"`
	Attempts            []AnswerAttempt `json:"attempts"`
}
type ReviewQueueItem struct {
	StudentID          int64     `json:"student_id"`
	StudentName        string    `json:"student_name"`
	CourseID           int64     `json:"course_id"`
	CourseTitle        string    `json:"course_title"`
	CourseEnrollmentID int64     `json:"course_enrollment_id"`
	LessonID           int64     `json:"lesson_id"`
	LessonTitle        string    `json:"lesson_title"`
	FirstSubmittedAt   time.Time `json:"first_submitted_at"`
	PendingAnswers     int       `json:"pending_answers"`
	ReviewedAnswers    int       `json:"reviewed_answers"`
	TotalQuestions     int       `json:"total_questions"`
	LessonStatus       string    `json:"lesson_status"`
}
type CourseEnrollment struct {
	ID             int64      `json:"id"`
	StudentID      int64      `json:"student_id"`
	CourseID       int64      `json:"course_id"`
	CourseTitle    string     `json:"course_title"`
	RunNumber      int        `json:"run_number"`
	Mode           string     `json:"mode"`
	CuratorStaffID *int64     `json:"curator_staff_id,omitempty"`
	Status         string     `json:"status"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}
type CourseEnrollmentLesson struct {
	LessonID             int64  `json:"lesson_id"`
	LessonVersionID      int64  `json:"lesson_version_id"`
	Position             int    `json:"position"`
	Title                string `json:"title"`
	EnrollmentID         *int64 `json:"enrollment_id,omitempty"`
	Status               string `json:"status"`
	TotalQuestions       int    `json:"total_questions"`
	AnsweredQuestions    int    `json:"answered_questions"`
	PendingReviews       int    `json:"pending_reviews"`
	NeedsRevision        int    `json:"needs_revision"`
	NeedsRevisionAnswers int    `json:"needs_revision_answers"`
}
type CourseAccess struct {
	Enrollment CourseEnrollment         `json:"enrollment"`
	Lessons    []CourseEnrollmentLesson `json:"lessons"`
}

type ReferralAssignmentResult struct {
	CuratorStaffID   int64  `json:"curator_staff_id"`
	Assigned         bool   `json:"assigned"`
	AlreadyAssigned  bool   `json:"already_assigned"`
	CourseModePolicy string `json:"course_mode_policy"`
}
type LessonReferralAssignmentResult struct {
	CuratorStaffID  int64  `json:"curator_staff_id"`
	CourseID        int64  `json:"course_id"`
	CourseTitle     string `json:"course_title"`
	LessonID        int64  `json:"lesson_id"`
	LessonTitle     string `json:"lesson_title"`
	Assigned        bool   `json:"assigned"`
	AlreadyAssigned bool   `json:"already_assigned"`
}
