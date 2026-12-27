package service

import (
	"context"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

type StudentProgressSummaryStore interface {
	GetStudentProgressSummaries(context.Context, []int64) ([]domain.StudentProgressSummary, error)
}

// GetStudentProgressSummaries exposes only learning-owned aggregates. User Service
// supplies the already-authorized student IDs and combines them with identity data.
func (s *DashboardStatisticsService) GetStudentProgressSummaries(
	ctx context.Context,
	studentIDs []int64,
) ([]domain.StudentProgressSummary, error) {
	if s == nil || s.learning == nil || len(studentIDs) > 500 {
		return nil, domain.ErrInvalidInput
	}
	for _, id := range studentIDs {
		if id <= 0 {
			return nil, domain.ErrInvalidInput
		}
	}
	store, ok := s.learning.(StudentProgressSummaryStore)
	if !ok {
		return nil, domain.ErrInvalidState
	}
	return store.GetStudentProgressSummaries(ctx, studentIDs)
}
