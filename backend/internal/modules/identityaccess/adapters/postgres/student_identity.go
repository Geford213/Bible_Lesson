package postgres

import (
	"context"
	"errors"

	legacydomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	legacyrepository "github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StudentIdentityRepository adapts the existing RLS-aware student repository.
// Reusing it keeps transaction-local RLS context and established registration
// concurrency semantics unchanged while the persistence code is migrated later.
type StudentIdentityRepository struct {
	legacy *legacyrepository.StudentRepository
}

func NewStudentIdentityRepository(runtimePool, systemPool *pgxpool.Pool) *StudentIdentityRepository {
	return &StudentIdentityRepository{
		legacy: legacyrepository.NewStudentRepositoryWithPools(runtimePool, systemPool),
	}
}

var _ ports.StudentIdentityRepository = (*StudentIdentityRepository)(nil)

func (r *StudentIdentityRepository) EnsureByTelegramID(
	ctx context.Context,
	params domain.EnsureStudent,
) (domain.Student, error) {
	if r == nil || r.legacy == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := r.legacy.EnsureByTelegramID(ctx, legacydomain.EnsureStudentParams{
		TelegramID:       int64(params.TelegramID),
		DisplayName:      params.DisplayName,
		TelegramUsername: params.TelegramUsername,
		PreferredName:    params.PreferredName,
	})
	if err != nil {
		return domain.Student{}, mapStudentRepositoryError(err)
	}
	return mapStudent(student), nil
}

func (r *StudentIdentityRepository) GetByID(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.Student, error) {
	if r == nil || r.legacy == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := r.legacy.GetByID(ctx, int64(studentID))
	if err != nil {
		return domain.Student{}, mapStudentRepositoryError(err)
	}
	return mapStudent(student), nil
}

func (r *StudentIdentityRepository) GetByTelegramID(
	ctx context.Context,
	telegramID domain.TelegramUserID,
) (domain.Student, error) {
	if r == nil || r.legacy == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := r.legacy.GetByTelegramID(ctx, int64(telegramID))
	if err != nil {
		return domain.Student{}, mapStudentRepositoryError(err)
	}
	return mapStudent(student), nil
}

func (r *StudentIdentityRepository) UpdateProfile(
	ctx context.Context,
	params domain.UpdateStudentProfile,
) (domain.Student, error) {
	if r == nil || r.legacy == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := r.legacy.UpdateProfile(ctx, legacydomain.UpdateStudentProfileParams{
		StudentID:        int64(params.StudentID),
		DisplayName:      params.DisplayName,
		TelegramUsername: params.TelegramUsername,
		PreferredName:    params.PreferredName,
	})
	if err != nil {
		return domain.Student{}, mapStudentRepositoryError(err)
	}
	return mapStudent(student), nil
}

func mapStudent(student legacydomain.Student) domain.Student {
	return domain.Student{
		ID:               domain.StudentID(student.ID),
		TelegramID:       domain.TelegramUserID(student.TelegramID),
		DisplayName:      student.DisplayName,
		TelegramUsername: student.TelegramUsername,
		PreferredName:    student.PreferredName,
		Status:            domain.AccountStatus(student.AccountStatus),
		RegisteredAt:      student.RegisteredAt,
		LastActiveAt:      student.LastActiveAt,
		UpdatedAt:         student.UpdatedAt,
	}
}

func mapStudentRepositoryError(err error) error {
	switch {
	case errors.Is(err, legacydomain.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, legacydomain.ErrInvalidInput):
		return domain.ErrInvalidInput
	case errors.Is(err, legacydomain.ErrInvalidState):
		return domain.ErrInvalidState
	case errors.Is(err, legacydomain.ErrConflict):
		return domain.ErrConflict
	default:
		return err
	}
}
