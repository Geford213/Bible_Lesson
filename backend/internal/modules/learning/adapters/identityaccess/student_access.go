package identityaccess

import (
	"context"
	"errors"
	"fmt"

	identityaccessapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

// StudentAccessAdapter translates Learning's ports into Identity's public
// account-access capability. It forwards the caller context unchanged so the
// transactional check joins the existing Learning Unit of Work.
type StudentAccessAdapter struct {
	identity identityaccessapi.StudentAccessService
}

func NewStudentAccessAdapter(identity identityaccessapi.StudentAccessService) *StudentAccessAdapter {
	if identity == nil {
		return nil
	}
	return &StudentAccessAdapter{identity: identity}
}

func (adapter *StudentAccessAdapter) CheckActiveStudent(
	ctx context.Context,
	studentID domain.StudentID,
) error {
	if adapter == nil || adapter.identity == nil {
		return domain.ErrInvalidState
	}
	if !studentID.IsValid() {
		return domain.ErrInvalidIdentifier
	}
	if err := adapter.identity.CheckActiveStudent(ctx, int64(studentID)); err != nil {
		return mapIdentityAccessError(err)
	}
	return nil
}

func (adapter *StudentAccessAdapter) EnsureActiveStudent(
	ctx context.Context,
	studentID domain.StudentID,
) error {
	if adapter == nil || adapter.identity == nil {
		return domain.ErrInvalidState
	}
	if !studentID.IsValid() {
		return domain.ErrInvalidIdentifier
	}
	if err := adapter.identity.EnsureActiveStudent(ctx, int64(studentID)); err != nil {
		return mapIdentityAccessError(err)
	}
	return nil
}

func mapIdentityAccessError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, identityaccessapi.ErrNotFound):
		return fmt.Errorf("%w: %w", domain.ErrNotFound, err)
	case errors.Is(err, identityaccessapi.ErrStudentInactive):
		return fmt.Errorf("%w: %w", domain.ErrStudentInactive, err)
	case errors.Is(err, identityaccessapi.ErrInvalidInput):
		return fmt.Errorf("%w: %w", domain.ErrInvalidIdentifier, err)
	case errors.Is(err, identityaccessapi.ErrInvalidState):
		return fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
	default:
		return err
	}
}

var (
	_ ports.ActiveStudentReader  = (*StudentAccessAdapter)(nil)
	_ ports.StudentAccessChecker = (*StudentAccessAdapter)(nil)
)
