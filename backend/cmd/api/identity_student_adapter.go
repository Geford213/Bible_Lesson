package main

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/telegrambot"
)

// identityStudentStoreAdapter preserves the legacy service DTO boundary while
// routing every student identity write/read through Identity & Access Public API.
type identityStudentStoreAdapter struct {
	identity identityapi.StudentIdentityService
}

func newIdentityStudentStoreAdapter(identity identityapi.StudentIdentityService) *identityStudentStoreAdapter {
	if identity == nil {
		return nil
	}
	return &identityStudentStoreAdapter{identity: identity}
}

func (a *identityStudentStoreAdapter) EnsureByTelegramID(ctx context.Context, params domain.EnsureStudentParams) (domain.Student, error) {
	if a == nil || a.identity == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := a.identity.EnsureByTelegramID(ctx, identityapi.EnsureStudentCommand{
		TelegramID: params.TelegramID, DisplayName: params.DisplayName,
		TelegramUsername: params.TelegramUsername, PreferredName: params.PreferredName,
	})
	if err != nil {
		return domain.Student{}, mapIdentityStudentError(err)
	}
	return legacyStudentIdentity(student), nil
}

func (a *identityStudentStoreAdapter) GetByID(ctx context.Context, studentID int64) (domain.Student, error) {
	if a == nil || a.identity == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := a.identity.GetByID(ctx, studentID)
	if err != nil {
		return domain.Student{}, mapIdentityStudentError(err)
	}
	return legacyStudentIdentity(student), nil
}

func (a *identityStudentStoreAdapter) GetByTelegramID(ctx context.Context, telegramID int64) (domain.Student, error) {
	if a == nil || a.identity == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := a.identity.GetByTelegramID(ctx, telegramID)
	if err != nil {
		return domain.Student{}, mapIdentityStudentError(err)
	}
	return legacyStudentIdentity(student), nil
}

func (a *identityStudentStoreAdapter) UpdateProfile(ctx context.Context, params domain.UpdateStudentProfileParams) (domain.Student, error) {
	if a == nil || a.identity == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := a.identity.UpdateProfile(ctx, identityapi.UpdateStudentProfileCommand{
		StudentID: params.StudentID, DisplayName: params.DisplayName,
		TelegramUsername: params.TelegramUsername, PreferredName: params.PreferredName,
	})
	if err != nil {
		return domain.Student{}, mapIdentityStudentError(err)
	}
	return legacyStudentIdentity(student), nil
}

func legacyStudentIdentity(student identityapi.StudentIdentity) domain.Student {
	return domain.Student{
		ID: student.ID, TelegramID: student.TelegramID, DisplayName: student.DisplayName,
		TelegramUsername: student.TelegramUsername, PreferredName: student.PreferredName,
		AccountStatus: student.AccountStatus, RegisteredAt: student.RegisteredAt,
		LastActiveAt: student.LastActiveAt, UpdatedAt: student.UpdatedAt,
	}
}

func mapIdentityStudentError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, identityapi.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, identityapi.ErrConflict):
		return domain.ErrConflict
	case errors.Is(err, identityapi.ErrInvalidInput):
		return domain.ErrInvalidInput
	case errors.Is(err, identityapi.ErrInvalidState), errors.Is(err, identityapi.ErrStudentInactive):
		return domain.ErrInvalidState
	default:
		return err
	}
}

var _ service.StudentStore = (*identityStudentStoreAdapter)(nil)

var _ telegrambot.StudentRegistrar = (*identityStudentStoreAdapter)(nil)
