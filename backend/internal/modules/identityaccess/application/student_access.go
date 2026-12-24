package application

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

// StudentAccessService exposes account-status checks without leaking identity
// persistence details to consuming modules.
type StudentAccessService struct {
	students ports.StudentAccessRepository
}

func NewStudentAccessService(students ports.StudentAccessRepository) *StudentAccessService {
	return &StudentAccessService{students: students}
}

// CheckActiveStudent performs the advisory read used before expensive reads.
func (s *StudentAccessService) CheckActiveStudent(
	ctx context.Context,
	studentID domain.StudentID,
) error {
	if s == nil || s.students == nil {
		return domain.ErrInvalidState
	}
	if !studentID.Valid() {
		return domain.ErrInvalidInput
	}
	return s.students.CheckActiveStudent(ctx, studentID)
}

// EnsureActiveStudent repeats the status check while holding the student row
// lock in the caller's Unit of Work. It must not create another transaction.
func (s *StudentAccessService) EnsureActiveStudent(
	ctx context.Context,
	studentID domain.StudentID,
) error {
	if s == nil || s.students == nil {
		return domain.ErrInvalidState
	}
	if !studentID.Valid() {
		return domain.ErrInvalidInput
	}
	return s.students.EnsureActiveStudent(ctx, studentID)
}
