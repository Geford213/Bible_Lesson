package service

import (
	"context"
	"encoding/json"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

type StudentLearningPrivacyStore interface {
	ExportStudentLearningData(context.Context, int64) (json.RawMessage, error)
	DeleteStudentLearningData(context.Context, int64) error
}

func (s *DashboardStatisticsService) ExportStudentLearningData(ctx context.Context, studentID int64) (json.RawMessage, error) {
	if s == nil || s.learning == nil || studentID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	store, ok := s.learning.(StudentLearningPrivacyStore)
	if !ok {
		return nil, domain.ErrInvalidState
	}
	return store.ExportStudentLearningData(ctx, studentID)
}

func (s *DashboardStatisticsService) DeleteStudentLearningData(ctx context.Context, studentID int64) error {
	if s == nil || s.learning == nil || studentID <= 0 {
		return domain.ErrInvalidInput
	}
	store, ok := s.learning.(StudentLearningPrivacyStore)
	if !ok {
		return domain.ErrInvalidState
	}
	return store.DeleteStudentLearningData(ctx, studentID)
}
