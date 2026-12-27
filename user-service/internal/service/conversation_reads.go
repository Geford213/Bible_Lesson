package service

import (
	"context"
	"github.com/Quantum103/Tele_arch/user-service/internal/models"
)

func (s *ConversationService) MarkReadForCurator(ctx context.Context, curatorStaffID, conversationID int64) (int64, error) {
	if curatorStaffID <= 0 || conversationID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	return s.store.MarkReadForCurator(ctx, curatorStaffID, conversationID)
}

func (s *ConversationService) MarkReadForStudent(ctx context.Context, studentID, conversationID int64) (int64, error) {
	if studentID <= 0 || conversationID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	return s.store.MarkReadForStudent(ctx, studentID, conversationID)
}

func (s *ConversationService) UnreadCountForCurator(ctx context.Context, curatorStaffID int64) (int64, error) {
	if curatorStaffID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	return s.store.UnreadCountForCurator(ctx, curatorStaffID)
}

func (s *ConversationService) UnreadCountForStudent(ctx context.Context, studentID int64) (int64, error) {
	if studentID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	return s.store.UnreadCountForStudent(ctx, studentID)
}
