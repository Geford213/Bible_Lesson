package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

// StaffManagementStore contains only student and curator assignment persistence.
// Staff accounts, roles, passwords and MFA are owned by Identity & Access.
type StaffManagementStore interface {
	ListStudentsForStaff(context.Context, int64) ([]domain.AdminStudent, error)
	AssignStudentCurator(context.Context, int64, int64, int64) error
	EndStudentCuratorAssignment(context.Context, int64, int64) error
}

// StaffManagementService contains staff-facing student and curator assignment operations.
// Authorization is rechecked by the repository and HTTP middleware.
type StaffManagementService struct {
	store  StaffManagementStore
	events ConversationEventPublisher
}

func NewStaffManagementService(store StaffManagementStore, eventPublishers ...ConversationEventPublisher) *StaffManagementService {
	service := &StaffManagementService{store: store}
	if len(eventPublishers) > 0 {
		service.events = eventPublishers[0]
	}
	return service
}

func (s *StaffManagementService) ListStudents(ctx context.Context, actorID int64) ([]domain.AdminStudent, error) {
	if actorID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListStudentsForStaff(ctx, actorID)
}

// SetStudentLabel changes only the internal staff-facing name. An empty label clears the override.
func (s *StaffManagementService) SetStudentLabel(ctx context.Context, actorID, studentID int64, label string) error {
	label = strings.TrimSpace(label)
	if actorID <= 0 || studentID <= 0 || !utf8.ValidString(label) ||
		utf8.RuneCountInString(label) > 120 || strings.ContainsAny(label, "\r\n\t") {
		return domain.ErrInvalidInput
	}
	updater, ok := s.store.(interface {
		SetStudentLabel(context.Context, int64, int64, string) error
	})
	if !ok {
		return domain.ErrInvalidState
	}
	return updater.SetStudentLabel(ctx, actorID, studentID, label)
}

func (s *StaffManagementService) AssignCurator(ctx context.Context, actorID, studentID, curatorStaffID int64) error {
	if actorID <= 0 || studentID <= 0 || curatorStaffID <= 0 {
		return domain.ErrInvalidInput
	}
	if err := s.store.AssignStudentCurator(ctx, actorID, studentID, curatorStaffID); err != nil {
		return err
	}
	if s.events != nil {
		s.events.PublishConversationChanged()
	}
	return nil
}

func (s *StaffManagementService) EndCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if actorID <= 0 || studentID <= 0 {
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
