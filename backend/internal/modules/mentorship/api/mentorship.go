package api

import (
	"context"
	"errors"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
)

var (
	ErrInvalidInput = errors.New("mentorship: invalid input")
	ErrInvalidState = errors.New("mentorship: invalid state")
	ErrNotFound     = errors.New("mentorship: not found")
	ErrConflict     = errors.New("mentorship: conflict")
	ErrNoCurator    = errors.New("mentorship: no active curator is available")
)

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrInvalidInput):
		return ErrInvalidInput
	case errors.Is(err, domain.ErrInvalidState):
		return ErrInvalidState
	case errors.Is(err, domain.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, domain.ErrConflict):
		return ErrConflict
	case errors.Is(err, domain.ErrNoCurator):
		return ErrNoCurator
	default:
		return err
	}
}

// Public DTOs keep the Mentorship Domain model private to this module.
type Coordinator struct {
	StaffID int64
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

// Mentorship is the public contract for curator assignment and review workflows.
type Mentorship interface {
	EnsureStudentAssigned(context.Context, int64) error
	AssignCurator(context.Context, int64, int64, int64) error
	EndCuratorAssignment(context.Context, int64, int64) error
	ListReviewQueue(context.Context, int64) ([]ReviewQueueItem, error)
	ListCourseLessons(context.Context, int64, int64, int64) (CourseAccess, error)
	ListLessonAnswers(context.Context, int64, int64, int64, int64) ([]CuratorAnswer, error)
	ApproveLesson(context.Context, int64, int64, int64, int64) (int, error)
	ReviewAttempt(context.Context, int64, int64, string, string) (Review, error)
	EnsureCourseCoordinator(context.Context, int64) (Coordinator, error)
	AssignStudentByReferral(context.Context, int64, string) (ReferralAssignmentResult, error)
	AssignStudentByLessonReferral(context.Context, int64, string) (LessonReferralAssignmentResult, error)
}

type mentorship struct {
	service *application.Service
}

func NewMentorship(service *application.Service) Mentorship {
	if service == nil {
		return nil
	}
	return &mentorship{service: service}
}

func (m *mentorship) EnsureStudentAssigned(ctx context.Context, studentID int64) error {
	return mapError(m.service.EnsureStudentAssigned(ctx, studentID))
}

func (m *mentorship) AssignCurator(ctx context.Context, actorID, studentID, curatorID int64) error {
	return mapError(m.service.AssignCurator(ctx, actorID, studentID, curatorID))
}

func (m *mentorship) EndCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	return mapError(m.service.EndCuratorAssignment(ctx, actorID, studentID))
}

func (m *mentorship) ListReviewQueue(ctx context.Context, staffID int64) ([]ReviewQueueItem, error) {
	values, err := m.service.ListReviewQueue(ctx, staffID)
	if err != nil || values == nil {
		return nil, mapError(err)
	}
	result := make([]ReviewQueueItem, 0, len(values))
	for _, value := range values {
		result = append(result, ReviewQueueItem{
			StudentID: value.StudentID, StudentName: value.StudentName, CourseID: value.CourseID,
			CourseTitle: value.CourseTitle, CourseEnrollmentID: value.CourseEnrollmentID,
			LessonID: value.LessonID, LessonTitle: value.LessonTitle,
			FirstSubmittedAt: value.FirstSubmittedAt, PendingAnswers: value.PendingAnswers,
			ReviewedAnswers: value.ReviewedAnswers, TotalQuestions: value.TotalQuestions,
			LessonStatus: value.LessonStatus,
		})
	}
	return result, nil
}

func (m *mentorship) ListCourseLessons(ctx context.Context, staffID, studentID, runID int64) (CourseAccess, error) {
	value, err := m.service.ListCourseLessons(ctx, staffID, studentID, runID)
	return courseAccessFromDomain(value), mapError(err)
}

func (m *mentorship) ListLessonAnswers(ctx context.Context, staffID, studentID, runID, lessonID int64) ([]CuratorAnswer, error) {
	values, err := m.service.ListLessonAnswers(ctx, staffID, studentID, runID, lessonID)
	if err != nil || values == nil {
		return nil, mapError(err)
	}
	result := make([]CuratorAnswer, 0, len(values))
	for _, value := range values {
		result = append(result, curatorAnswerFromDomain(value))
	}
	return result, nil
}

func (m *mentorship) ApproveLesson(ctx context.Context, staffID, studentID, runID, lessonID int64) (int, error) {
	value, err := m.service.ApproveLesson(ctx, staffID, studentID, runID, lessonID)
	return value, mapError(err)
}

func (m *mentorship) ReviewAttempt(ctx context.Context, staffID, attemptID int64, decision, feedback string) (Review, error) {
	value, err := m.service.ReviewAttempt(ctx, staffID, attemptID, decision, feedback)
	return reviewFromDomain(value), mapError(err)
}

func (m *mentorship) EnsureCourseCoordinator(ctx context.Context, studentID int64) (Coordinator, error) {
	value, err := m.service.EnsureCourseCoordinator(ctx, studentID)
	return Coordinator{StaffID: value.StaffID}, mapError(err)
}

func (m *mentorship) AssignStudentByReferral(ctx context.Context, studentID int64, code string) (ReferralAssignmentResult, error) {
	value, err := m.service.AssignStudentByReferral(ctx, studentID, code)
	return ReferralAssignmentResult{
		CuratorStaffID: value.CuratorStaffID, Assigned: value.Assigned,
		AlreadyAssigned: value.AlreadyAssigned, CourseModePolicy: value.CourseModePolicy,
	}, mapError(err)
}

func (m *mentorship) AssignStudentByLessonReferral(ctx context.Context, studentID int64, code string) (LessonReferralAssignmentResult, error) {
	value, err := m.service.AssignStudentByLessonReferral(ctx, studentID, code)
	return LessonReferralAssignmentResult{
		CuratorStaffID: value.CuratorStaffID, CourseID: value.CourseID, CourseTitle: value.CourseTitle,
		LessonID: value.LessonID, LessonTitle: value.LessonTitle,
		Assigned: value.Assigned, AlreadyAssigned: value.AlreadyAssigned,
	}, mapError(err)
}

func courseAccessFromDomain(value domain.CourseAccess) CourseAccess {
	result := CourseAccess{Enrollment: courseEnrollmentFromDomain(value.Enrollment)}
	if value.Lessons != nil {
		result.Lessons = make([]CourseEnrollmentLesson, 0, len(value.Lessons))
		for _, lesson := range value.Lessons {
			result.Lessons = append(result.Lessons, CourseEnrollmentLesson{
				LessonID: lesson.LessonID, LessonVersionID: lesson.LessonVersionID,
				Position: lesson.Position, Title: lesson.Title, EnrollmentID: lesson.EnrollmentID,
				Status: lesson.Status, TotalQuestions: lesson.TotalQuestions,
				AnsweredQuestions: lesson.AnsweredQuestions, PendingReviews: lesson.PendingReviews,
				NeedsRevision: lesson.NeedsRevision, NeedsRevisionAnswers: lesson.NeedsRevisionAnswers,
			})
		}
	}
	return result
}

func courseEnrollmentFromDomain(value domain.CourseEnrollment) CourseEnrollment {
	return CourseEnrollment{
		ID: value.ID, StudentID: value.StudentID, CourseID: value.CourseID, CourseTitle: value.CourseTitle,
		RunNumber: value.RunNumber, Mode: value.Mode, CuratorStaffID: value.CuratorStaffID,
		Status: value.Status, StartedAt: value.StartedAt, CompletedAt: value.CompletedAt,
		CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt,
	}
}

func curatorAnswerFromDomain(value domain.CuratorAnswer) CuratorAnswer {
	result := CuratorAnswer{
		QuestionID: value.QuestionID, QuestionNumber: value.QuestionNumber, Prompt: value.Prompt,
		AnswerType: value.AnswerType, ExpectedAnswer: value.ExpectedAnswer,
		CorrectOptions: value.CorrectOptions, AttemptID: value.AttemptID,
		SubmittedAnswer: value.SubmittedAnswer, SelectedOptionIDs: value.SelectedOptionIDs,
		ProcessingStatus: value.ProcessingStatus, ReviewDecision: value.ReviewDecision,
		ReviewFeedback: value.ReviewFeedback, ReviewStatus: value.ReviewStatus,
		ReviewedAt: value.ReviewedAt, ReviewerStaffID: value.ReviewerStaffID,
		ReviewerDisplayName: value.ReviewerDisplayName, SubmittedAt: value.SubmittedAt,
	}
	if value.Attempts != nil {
		result.Attempts = make([]AnswerAttempt, 0, len(value.Attempts))
		for _, attempt := range value.Attempts {
			result.Attempts = append(result.Attempts, AnswerAttempt{
				ID: attempt.ID, AnswerID: attempt.AnswerID, SubmittedAnswer: attempt.SubmittedAnswer,
				ProcessingStatus: attempt.ProcessingStatus, EvaluationResult: attempt.EvaluationResult,
				Explanation: attempt.Explanation, MissingPoints: attempt.MissingPoints,
				SelectedOptionIDs: attempt.SelectedOptionIDs, CreatedAt: attempt.CreatedAt,
				CompletedAt: attempt.CompletedAt,
			})
		}
	}
	return result
}

func reviewFromDomain(value domain.Review) Review {
	return Review{
		ID: value.ID, AnswerAttemptID: value.AnswerAttemptID, CuratorStaffID: value.CuratorStaffID,
		Decision: value.Decision, Feedback: value.Feedback, ReviewedAt: value.ReviewedAt,
		Replayed: value.Replayed,
	}
}

var _ Mentorship = (*mentorship)(nil)
