package application

import (
	"context"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

// StudentIdentityService contains student account/profile use cases only.
// Course progress, labels and curator assignment are deliberately excluded.
type StudentIdentityService struct {
	students ports.StudentIdentityRepository
}

func NewStudentIdentityService(students ports.StudentIdentityRepository) *StudentIdentityService {
	return &StudentIdentityService{students: students}
}

func (s *StudentIdentityService) EnsureByTelegramID(
	ctx context.Context,
	params domain.EnsureStudent,
) (domain.Student, error) {
	if s == nil || s.students == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	params.DisplayName = strings.TrimSpace(params.DisplayName)
	if !params.TelegramID.Valid() || params.DisplayName == "" {
		return domain.Student{}, domain.ErrInvalidInput
	}
	return s.students.EnsureByTelegramID(ctx, params)
}

func (s *StudentIdentityService) GetByID(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.Student, error) {
	if s == nil || s.students == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	if !studentID.Valid() {
		return domain.Student{}, domain.ErrInvalidInput
	}
	return s.students.GetByID(ctx, studentID)
}

func (s *StudentIdentityService) GetByTelegramID(
	ctx context.Context,
	telegramID domain.TelegramUserID,
) (domain.Student, error) {
	if s == nil || s.students == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	if !telegramID.Valid() {
		return domain.Student{}, domain.ErrInvalidInput
	}
	return s.students.GetByTelegramID(ctx, telegramID)
}

func (s *StudentIdentityService) UpdateProfile(
	ctx context.Context,
	params domain.UpdateStudentProfile,
) (domain.Student, error) {
	if s == nil || s.students == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	params.DisplayName = strings.TrimSpace(params.DisplayName)
	if !params.StudentID.Valid() || params.DisplayName == "" {
		return domain.Student{}, domain.ErrInvalidInput
	}
	return s.students.UpdateProfile(ctx, params)
}
