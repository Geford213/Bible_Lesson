package domain

import "time"

// Enrollment is Learning's persistence projection for one exact lesson version.
// CourseRunID is nil only for the historical standalone-lesson compatibility path.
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

type AnswerSubmission struct {
	StudentID         int64
	EnrollmentID      int64
	QuestionID        int64
	AnswerText        string
	SelectedOptionIDs []int64
	IdempotencyKey    string
}

type SavedAnswer struct {
	AnswerID          int64     `json:"answer_id"`
	AttemptID         int64     `json:"attempt_id,omitempty"`
	AnswerText        string    `json:"answer_text"`
	SelectedOptionIDs []int64   `json:"selected_option_ids"`
	ProcessingStatus  string    `json:"processing_status"`
	Replayed          bool      `json:"replayed,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type SubmissionResult struct {
	Answer   SavedAnswer
	Progress Progress
}

type LearningQuestion struct {
	ID              int64
	LessonVersionID int64
	Note            *string
	QuestionNumber  int
	Prompt          string
	AnswerType      string
	Options         []LearningQuestionOption
	BiblePassages   []LearningBiblePassage
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type LearningQuestionOption struct {
	ID   int64
	Key  string
	Text string
}

type LearningBiblePassage struct {
	ID              int64
	BookName        string
	Chapter         int
	StartVerse      int
	EndVerse        int
	TranslationName *string
	PassageText     *string
	SourceNote      *string
}

type NavigationState struct {
	Question      LearningQuestion
	SavedAnswer   *SavedAnswer
	LatestAttempt *AnswerAttempt
	Progress      Progress
	StaleCallback bool
}

type LessonQuestionsState struct {
	Progress          Progress
	LessonDescription *string
	Questions         []NavigationState
}

var (
	ErrNoNextQuestion     = errNoNextQuestion
	ErrNoPreviousQuestion = errNoPreviousQuestion
)


type EvaluationParams struct {
	AttemptID     int64
	Result        string
	Explanation   *string
	MissingPoints []string
	Provider      string
	Model         string
	Duration      time.Duration
}

type AttemptFailureParams struct {
	AttemptID int64
	Provider  string
	Model     string
	ErrorCode string
	Duration  time.Duration
}

type AnswerAttempt struct {
	ID                  int64      `json:"id"`
	AnswerID            int64      `json:"answer_id"`
	SubmittedAnswer     string     `json:"submitted_answer"`
	ProcessingStatus    string     `json:"processing_status"`
	EvaluationResult    *string    `json:"evaluation_result,omitempty"`
	Explanation         *string    `json:"explanation,omitempty"`
	MissingPoints       []string   `json:"missing_points"`
	Provider            *string    `json:"provider,omitempty"`
	Model               *string    `json:"model,omitempty"`
	DurationMS          *int32     `json:"duration_ms,omitempty"`
	ErrorCode           *string    `json:"error_code,omitempty"`
	ReviewDecision      *string    `json:"review_decision,omitempty"`
	ReviewFeedback      *string    `json:"review_feedback,omitempty"`
	ReviewedAt          *time.Time `json:"reviewed_at,omitempty"`
	ReviewerStaffID     *int64     `json:"reviewer_staff_id,omitempty"`
	ReviewerDisplayName *string    `json:"reviewer_display_name,omitempty"`
	SelectedOptionIDs   []int64    `json:"selected_option_ids"`
	CreatedAt           time.Time  `json:"created_at"`
	CompletedAt         *time.Time `json:"completed_at,omitempty"`
}
