package application

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/ports"
)

type Service struct {
	store        ports.Store
	coordinators ports.CoordinatorAssigner
	events       ports.ConversationChangePublisher
}

func NewService(store ports.Store, coordinators ports.CoordinatorAssigner, events ports.ConversationChangePublisher) *Service {
	return &Service{store: store, coordinators: coordinators, events: events}
}

// EnsureStudentAssigned provisions a coordinator for an active student without
// moving assignment ownership into Identity & Access.
func (s *Service) EnsureStudentAssigned(ctx context.Context, studentID int64) error {
	if s == nil || s.store == nil || studentID <= 0 {
		return domain.ErrInvalidInput
	}
	if err := s.store.EnsureStudentAssigned(ctx, studentID); err != nil {
		return err
	}
	if s.events != nil {
		s.events.PublishConversationChanged()
	}
	return nil
}
func (s *Service) AssignCurator(ctx context.Context, actorID, studentID, curatorID int64) error {
	if s == nil || s.store == nil || actorID <= 0 || studentID <= 0 || curatorID <= 0 {
		return domain.ErrInvalidInput
	}
	if err := s.store.AssignStudentCurator(ctx, actorID, studentID, curatorID); err != nil {
		return err
	}
	if s.events != nil {
		s.events.PublishConversationChanged()
	}
	return nil
}
func (s *Service) EndCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if s == nil || s.store == nil || actorID <= 0 || studentID <= 0 {
		return domain.ErrInvalidInput
	}
	if err := s.store.EndStudentCuratorAssignment(ctx, actorID, studentID); err != nil {
		return err
	}
	if s.events != nil {
		s.events.PublishConversationChanged()
	}
	return nil
}
func (s *Service) ListReviewQueue(ctx context.Context, staffID int64) ([]domain.ReviewQueueItem, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListReviewQueue(ctx, staffID)
}
func (s *Service) ListCourseLessons(ctx context.Context, staffID, studentID, runID int64) (domain.CourseAccess, error) {
	if s == nil || s.store == nil || staffID <= 0 || studentID <= 0 || runID <= 0 {
		return domain.CourseAccess{}, domain.ErrInvalidInput
	}
	return s.store.ListCourseLessons(ctx, staffID, studentID, runID)
}
func (s *Service) ListLessonAnswers(ctx context.Context, staffID, studentID, runID, lessonID int64) ([]domain.CuratorAnswer, error) {
	if s == nil || s.store == nil || staffID <= 0 || studentID <= 0 || runID <= 0 || lessonID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListLessonAnswers(ctx, staffID, studentID, runID, lessonID)
}
func (s *Service) ApproveLesson(ctx context.Context, staffID, studentID, runID, lessonID int64) (int, error) {
	answers, err := s.ListLessonAnswers(ctx, staffID, studentID, runID, lessonID)
	if err != nil {
		return 0, err
	}
	if len(answers) == 0 {
		return 0, domain.ErrNotFound
	}
	pending := make([]domain.CuratorAnswer, 0, len(answers))
	for _, a := range answers {
		if a.AttemptID == nil {
			return 0, domain.ErrInvalidState
		}
		if a.ReviewDecision != nil {
			if *a.ReviewDecision == "approved" {
				continue
			}
			return 0, domain.ErrInvalidState
		}
		if a.ProcessingStatus != "pending" {
			return 0, domain.ErrInvalidState
		}
		pending = append(pending, a)
	}
	approved := 0
	for _, a := range pending {
		if _, err := s.ReviewAttempt(ctx, staffID, *a.AttemptID, "approved", ""); err != nil {
			return approved, err
		}
		approved++
	}
	return approved, nil
}
func (s *Service) ReviewAttempt(ctx context.Context, staffID, attemptID int64, decision, feedback string) (domain.Review, error) {
	decision = strings.TrimSpace(decision)
	feedback = strings.TrimSpace(feedback)
	if s == nil || s.store == nil || staffID <= 0 || attemptID <= 0 || (decision != "approved" && decision != "needs_revision") || len(feedback) > 4000 || (decision == "needs_revision" && feedback == "") {
		return domain.Review{}, domain.ErrInvalidInput
	}
	return s.store.ReviewAttempt(ctx, domain.ReviewCommand{CuratorStaffID: staffID, AttemptID: attemptID, Decision: decision, Feedback: feedback})
}

func validReferralCode(code string) bool {
	if len(code) == 45 && strings.HasPrefix(code, "c_") {
		for _, char := range code[2:] {
			if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
				(char >= '0' && char <= '9') || char == '_' || char == '-' {
				continue
			}
			return false
		}
		return true
	}
	if len(code) != 64 || (!strings.HasPrefix(code, "c_") && !strings.HasPrefix(code, "k_")) {
		return false
	}
	raw, err := hex.DecodeString(code[2:])
	return err == nil && len(raw) == 31 && hex.EncodeToString(raw) == code[2:]
}

func validLessonReferralCode(code string) bool {
	if len(code) != 64 || !strings.HasPrefix(code, "l_") {
		return false
	}
	raw, err := hex.DecodeString(code[2:])
	return err == nil && len(raw) == 31 && hex.EncodeToString(raw) == code[2:]
}

func (s *Service) AssignStudentByReferral(ctx context.Context, studentID int64, code string) (domain.ReferralAssignmentResult, error) {
	code = strings.TrimSpace(code)
	if s == nil || s.store == nil || studentID <= 0 || !validReferralCode(code) {
		return domain.ReferralAssignmentResult{}, domain.ErrInvalidInput
	}
	result, err := s.store.AssignStudentByReferral(ctx, studentID, code)
	if err != nil {
		return domain.ReferralAssignmentResult{}, err
	}
	if result.Assigned && s.events != nil {
		s.events.PublishConversationChanged()
	}
	return result, nil
}

func (s *Service) AssignStudentByLessonReferral(ctx context.Context, studentID int64, code string) (domain.LessonReferralAssignmentResult, error) {
	code = strings.TrimSpace(code)
	if s == nil || s.store == nil || studentID <= 0 || !validLessonReferralCode(code) {
		return domain.LessonReferralAssignmentResult{}, domain.ErrInvalidInput
	}
	result, err := s.store.AssignStudentByLessonReferral(ctx, studentID, code)
	if err != nil {
		return domain.LessonReferralAssignmentResult{}, err
	}
	if result.Assigned && s.events != nil {
		s.events.PublishConversationChanged()
	}
	return result, nil
}

func (s *Service) EnsureCourseCoordinator(ctx context.Context, studentID int64) (domain.Coordinator, error) {
	if s == nil || s.coordinators == nil || studentID <= 0 {
		return domain.Coordinator{}, domain.ErrInvalidInput
	}
	return s.coordinators.EnsureCourseCoordinator(ctx, studentID)
}
