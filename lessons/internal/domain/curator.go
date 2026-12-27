package domain

import "time"

// AnswerAttemptReview — неизменяемое решение куратора по конкретной отправленной попытке.
type AnswerAttemptReview struct {
	ID              int64     `json:"id"`
	AnswerAttemptID int64     `json:"answer_attempt_id"`
	CuratorStaffID  int64     `json:"curator_staff_id"`
	Decision        string    `json:"decision"`
	Feedback        string    `json:"feedback"`
	ReviewedAt      time.Time `json:"reviewed_at"`
	Replayed        bool      `json:"replayed,omitempty"`
}

type ReviewAnswerAttemptParams struct {
	CuratorStaffID int64
	AttemptID      int64
	Decision       string
	Feedback       string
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

type CuratorCourseAccess struct {
	Enrollment CourseEnrollment         `json:"enrollment"`
	Lessons    []CourseEnrollmentLesson `json:"lessons"`
}

// CuratorReviewQueueItem — сводная запись очереди: один ученик и один урок,
// независимо от количества ожидающих проверки ответов.
type CuratorReviewQueueItem struct {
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
