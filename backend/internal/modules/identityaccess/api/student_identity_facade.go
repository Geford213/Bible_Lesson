package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// NewStudentIdentityFacade adapts the module application use case to its
// transport-neutral public API.
func NewStudentIdentityFacade(useCases *application.StudentIdentityService) StudentIdentityService {
	return &studentIdentityFacade{useCases: useCases}
}

type studentIdentityFacade struct {
	useCases *application.StudentIdentityService
}

var _ StudentIdentityService = (*studentIdentityFacade)(nil)

func (f *studentIdentityFacade) EnsureByTelegramID(
	ctx context.Context,
	command EnsureStudentCommand,
) (StudentIdentity, error) {
	if f == nil || f.useCases == nil {
		return StudentIdentity{}, domain.ErrInvalidState
	}
	student, err := f.useCases.EnsureByTelegramID(ctx, domain.EnsureStudent{
		TelegramID:       domain.TelegramUserID(command.TelegramID),
		DisplayName:      command.DisplayName,
		TelegramUsername: command.TelegramUsername,
		PreferredName:    command.PreferredName,
	})
	if err != nil {
		return StudentIdentity{}, err
	}
	return mapStudentIdentity(student), nil
}

func (f *studentIdentityFacade) GetByID(ctx context.Context, studentID int64) (StudentIdentity, error) {
	if f == nil || f.useCases == nil {
		return StudentIdentity{}, domain.ErrInvalidState
	}
	student, err := f.useCases.GetByID(ctx, domain.StudentID(studentID))
	if err != nil {
		return StudentIdentity{}, err
	}
	return mapStudentIdentity(student), nil
}

func (f *studentIdentityFacade) GetByTelegramID(ctx context.Context, telegramID int64) (StudentIdentity, error) {
	if f == nil || f.useCases == nil {
		return StudentIdentity{}, domain.ErrInvalidState
	}
	student, err := f.useCases.GetByTelegramID(ctx, domain.TelegramUserID(telegramID))
	if err != nil {
		return StudentIdentity{}, err
	}
	return mapStudentIdentity(student), nil
}

func (f *studentIdentityFacade) UpdateProfile(
	ctx context.Context,
	command UpdateStudentProfileCommand,
) (StudentIdentity, error) {
	if f == nil || f.useCases == nil {
		return StudentIdentity{}, domain.ErrInvalidState
	}
	student, err := f.useCases.UpdateProfile(ctx, domain.UpdateStudentProfile{
		StudentID:        domain.StudentID(command.StudentID),
		DisplayName:      command.DisplayName,
		TelegramUsername: command.TelegramUsername,
		PreferredName:    command.PreferredName,
	})
	if err != nil {
		return StudentIdentity{}, err
	}
	return mapStudentIdentity(student), nil
}

func mapStudentIdentity(student domain.Student) StudentIdentity {
	return StudentIdentity{
		ID:               int64(student.ID),
		TelegramID:       int64(student.TelegramID),
		DisplayName:      student.DisplayName,
		TelegramUsername: student.TelegramUsername,
		PreferredName:    student.PreferredName,
		AccountStatus:    string(student.Status),
		RegisteredAt:     student.RegisteredAt,
		LastActiveAt:     student.LastActiveAt,
		UpdatedAt:        student.UpdatedAt,
	}
}
