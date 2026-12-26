package legacy

import (
	"context"
	"errors"
	"time"

	legacyDomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/ports"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
)

// Store is a transitional adapter around the existing assignment/review
// repositories. Business rules and public contracts live in Mentorship;
// repository SQL remains behind this module-owned adapter.
type Store struct {
	Assignments   *repository.StaffManagementRepository
	Reviews       *repository.CuratorLearningRepository
	Conversations *repository.ConversationRepository
}

func NewStore(assignments *repository.StaffManagementRepository, reviews *repository.CuratorLearningRepository, conversations *repository.ConversationRepository) *Store {
	return &Store{Assignments: assignments, Reviews: reviews, Conversations: conversations}
}

var _ ports.Store = (*Store)(nil)
var _ ports.CoordinatorAssigner = (*Store)(nil)

func (s *Store) AssignStudentCurator(ctx context.Context, actorID, studentID, curatorID int64) error {
	if s == nil || s.Assignments == nil {
		return domain.ErrInvalidState
	}
	return s.Assignments.AssignStudentCurator(ctx, actorID, studentID, curatorID)
}
func (s *Store) EndStudentCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if s == nil || s.Assignments == nil {
		return domain.ErrInvalidState
	}
	return s.Assignments.EndStudentCuratorAssignment(ctx, actorID, studentID)
}
func (s *Store) EnsureStudentAssigned(ctx context.Context, studentID int64) error {
	if s == nil || s.Assignments == nil {
		return domain.ErrInvalidState
	}
	return s.Assignments.EnsureStudentAssigned(ctx, studentID)
}
func (s *Store) ListReviewQueue(ctx context.Context, staffID int64) ([]domain.ReviewQueueItem, error) {
	if s == nil || s.Reviews == nil {
		return nil, domain.ErrInvalidState
	}
	values, err := s.Reviews.ListReviewQueue(ctx, staffID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ReviewQueueItem, 0, len(values))
	for _, v := range values {
		out = append(out, domain.ReviewQueueItem{
			StudentID: v.StudentID, StudentName: v.StudentName, CourseID: v.CourseID,
			CourseTitle: v.CourseTitle, CourseEnrollmentID: v.CourseEnrollmentID,
			LessonID: v.LessonID, LessonTitle: v.LessonTitle, FirstSubmittedAt: v.FirstSubmittedAt,
			PendingAnswers: v.PendingAnswers, ReviewedAnswers: v.ReviewedAnswers,
			TotalQuestions: v.TotalQuestions, LessonStatus: v.LessonStatus,
		})
	}
	return out, nil
}
func (s *Store) ListCourseLessons(ctx context.Context, staffID, studentID, runID int64) (domain.CourseAccess, error) {
	if s == nil || s.Reviews == nil {
		return domain.CourseAccess{}, domain.ErrInvalidState
	}
	v, err := s.Reviews.ListCourseLessons(ctx, staffID, studentID, runID)
	if err != nil {
		return domain.CourseAccess{}, err
	}
	out := domain.CourseAccess{
		Enrollment: mapEnrollment(v.Enrollment),
		Lessons:    make([]domain.CourseEnrollmentLesson, 0, len(v.Lessons)),
	}
	for _, l := range v.Lessons {
		out.Lessons = append(out.Lessons, domain.CourseEnrollmentLesson{
			LessonID: l.LessonID, LessonVersionID: l.LessonVersionID, Position: l.Position,
			Title: l.Title, EnrollmentID: cloneInt64(l.EnrollmentID), Status: l.Status,
			TotalQuestions: l.TotalQuestions, AnsweredQuestions: l.AnsweredQuestions,
			PendingReviews: l.PendingReviews, NeedsRevision: l.NeedsRevision,
			NeedsRevisionAnswers: l.NeedsRevisionAnswers,
		})
	}
	return out, nil
}
func (s *Store) ListLessonAnswers(ctx context.Context, staffID, studentID, runID, lessonID int64) ([]domain.CuratorAnswer, error) {
	if s == nil || s.Reviews == nil {
		return nil, domain.ErrInvalidState
	}
	values, err := s.Reviews.ListLessonAnswers(ctx, staffID, studentID, runID, lessonID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.CuratorAnswer, 0, len(values))
	for _, v := range values {
		item := domain.CuratorAnswer{
			QuestionID: v.QuestionID, QuestionNumber: v.QuestionNumber, Prompt: v.Prompt,
			AnswerType: v.AnswerType, ExpectedAnswer: v.ExpectedAnswer,
			CorrectOptions: append([]string(nil), v.CorrectOptions...), AttemptID: cloneInt64(v.AttemptID),
			SubmittedAnswer: v.SubmittedAnswer, SelectedOptionIDs: append([]int64(nil), v.SelectedOptionIDs...),
			ProcessingStatus: v.ProcessingStatus, ReviewDecision: cloneString(v.ReviewDecision),
			ReviewFeedback: cloneString(v.ReviewFeedback), ReviewStatus: v.ReviewStatus,
			ReviewedAt: cloneTime(v.ReviewedAt), ReviewerStaffID: cloneInt64(v.ReviewerStaffID),
			ReviewerDisplayName: cloneString(v.ReviewerDisplayName), SubmittedAt: cloneTime(v.SubmittedAt),
			Attempts: make([]domain.AnswerAttempt, 0, len(v.Attempts)),
		}
		for _, a := range v.Attempts {
			item.Attempts = append(item.Attempts, domain.AnswerAttempt{
				ID: a.ID, AnswerID: a.AnswerID, SubmittedAnswer: a.SubmittedAnswer,
				ProcessingStatus: a.ProcessingStatus, EvaluationResult: cloneString(a.EvaluationResult),
				Explanation: cloneString(a.Explanation), MissingPoints: append([]string(nil), a.MissingPoints...),
				SelectedOptionIDs: append([]int64(nil), a.SelectedOptionIDs...), CreatedAt: a.CreatedAt,
				CompletedAt: cloneTime(a.CompletedAt),
			})
		}
		out = append(out, item)
	}
	return out, nil
}
func (s *Store) ApproveLesson(ctx context.Context, staffID, studentID, runID, lessonID int64) (int, error) {
	if s == nil || s.Reviews == nil {
		return 0, domain.ErrInvalidState
	}
	return s.Reviews.ApproveLesson(ctx, staffID, studentID, runID, lessonID)
}

func (s *Store) ReviewAttempt(ctx context.Context, p domain.ReviewCommand) (domain.Review, error) {
	if s == nil || s.Reviews == nil {
		return domain.Review{}, domain.ErrInvalidState
	}
	v, err := s.Reviews.ReviewAttempt(ctx, legacyDomain.ReviewAnswerAttemptParams{
		CuratorStaffID: p.CuratorStaffID, AttemptID: p.AttemptID, Decision: p.Decision, Feedback: p.Feedback,
	})
	if err != nil {
		return domain.Review{}, err
	}
	return domain.Review{
		ID: v.ID, AnswerAttemptID: v.AnswerAttemptID, CuratorStaffID: v.CuratorStaffID,
		Decision: v.Decision, Feedback: v.Feedback, ReviewedAt: v.ReviewedAt, Replayed: v.Replayed,
	}, nil
}

func (s *Store) AssignStudentByReferral(ctx context.Context, studentID int64, code string) (domain.ReferralAssignmentResult, error) {
	if s == nil || s.Assignments == nil {
		return domain.ReferralAssignmentResult{}, domain.ErrInvalidState
	}
	v, err := s.Assignments.AssignStudentByReferral(ctx, studentID, code)
	if err != nil {
		return domain.ReferralAssignmentResult{}, err
	}
	return domain.ReferralAssignmentResult{
		CuratorStaffID: v.CuratorStaffID, Assigned: v.Assigned,
		AlreadyAssigned: v.AlreadyAssigned, CourseModePolicy: v.CourseModePolicy,
	}, nil
}

func (s *Store) AssignStudentByLessonReferral(ctx context.Context, studentID int64, code string) (domain.LessonReferralAssignmentResult, error) {
	if s == nil || s.Assignments == nil {
		return domain.LessonReferralAssignmentResult{}, domain.ErrInvalidState
	}
	v, err := s.Assignments.AssignStudentByLessonReferral(ctx, studentID, code)
	if err != nil {
		return domain.LessonReferralAssignmentResult{}, err
	}
	return domain.LessonReferralAssignmentResult{
		CuratorStaffID: v.CuratorStaffID, CourseID: v.CourseID, CourseTitle: v.CourseTitle,
		LessonID: v.LessonID, LessonTitle: v.LessonTitle,
		Assigned: v.Assigned, AlreadyAssigned: v.AlreadyAssigned,
	}, nil
}

func (s *Store) EnsureCourseCoordinator(ctx context.Context, studentID int64) (domain.Coordinator, error) {
	if s == nil || s.Conversations == nil || studentID <= 0 {
		return domain.Coordinator{}, domain.ErrInvalidInput
	}
	id, err := s.Conversations.EnsureCourseCoordinatorInTransaction(ctx, studentID)
	if errors.Is(err, repository.ErrNoAvailableCoordinator) {
		return domain.Coordinator{}, domain.ErrNoCurator
	}
	if err != nil {
		return domain.Coordinator{}, err
	}
	return domain.Coordinator{StaffID: id}, nil
}
func mapEnrollment(v legacyDomain.CourseEnrollment) domain.CourseEnrollment {
	return domain.CourseEnrollment{
		ID: v.ID, StudentID: v.StudentID, CourseID: v.CourseID, CourseTitle: v.CourseTitle,
		RunNumber: v.RunNumber, Mode: v.Mode, CuratorStaffID: cloneInt64(v.CuratorStaffID),
		Status: v.Status, StartedAt: cloneTime(v.StartedAt), CompletedAt: cloneTime(v.CompletedAt),
		CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
	}
}
func cloneString(v *string) *string {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
func cloneInt64(v *int64) *int64 {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
func cloneTime(v *time.Time) *time.Time {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
