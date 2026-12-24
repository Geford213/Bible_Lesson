package api

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// NewStudentAccessFacade exposes the application capability as a stable
// transport-neutral contract for peer modules.
func NewStudentAccessFacade(service *application.StudentAccessService) StudentAccessService {
	if service == nil {
		return nil
	}
	return &studentAccessFacade{service: service}
}

type studentAccessFacade struct {
	service *application.StudentAccessService
}

var _ StudentAccessService = (*studentAccessFacade)(nil)

func (f *studentAccessFacade) CheckActiveStudent(ctx context.Context, studentID int64) error {
	if f == nil || f.service == nil {
		return ErrInvalidState
	}
	if studentID <= 0 {
		return ErrInvalidInput
	}
	return mapStudentAccessError(f.service.CheckActiveStudent(ctx, domain.StudentID(studentID)))
}

func (f *studentAccessFacade) EnsureActiveStudent(ctx context.Context, studentID int64) error {
	if f == nil || f.service == nil {
		return ErrInvalidState
	}
	if studentID <= 0 {
		return ErrInvalidInput
	}
	return mapStudentAccessError(f.service.EnsureActiveStudent(ctx, domain.StudentID(studentID)))
}

func mapStudentAccessError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, domain.ErrStudentInactive):
		return ErrStudentInactive
	case errors.Is(err, domain.ErrInvalidInput):
		return ErrInvalidInput
	case errors.Is(err, domain.ErrInvalidState):
		return ErrInvalidState
	default:
		return err
	}
}
