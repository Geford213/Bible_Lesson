package service

import (
	"context"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

// GetStudentCabinet returns a compact student overview without loading lesson content.
func (s *LearningService) GetStudentCabinet(ctx context.Context, studentID int64) (domain.StudentCabinet, error) {
	if studentID <= 0 {
		return domain.StudentCabinet{}, domain.ErrInvalidInput
	}
	store, ok := s.courseEnrollments.(studentCabinetStore)
	if !ok {
		return domain.StudentCabinet{}, domain.ErrInvalidState
	}
	return store.GetStudentCabinet(ctx, studentID)
}

func (s *LearningService) requireActiveStudent(ctx context.Context, studentID int64) error {
	if studentID <= 0 {
		return domain.ErrInvalidInput
	}
	student, err := s.students.GetByID(ctx, studentID)
	if err != nil {
		return err
	}
	if student.AccountStatus != "active" {
		return domain.ErrInvalidState
	}
	return nil
}
