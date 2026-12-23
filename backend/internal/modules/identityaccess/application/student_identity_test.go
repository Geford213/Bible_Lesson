package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type studentIdentityStoreStub struct {
	ensured domain.Student
	err     error
}

func (s *studentIdentityStoreStub) EnsureByTelegramID(_ context.Context, params domain.EnsureStudent) (domain.Student, error) {
	if s.err != nil {
		return domain.Student{}, s.err
	}
	return s.ensured, nil
}

func (s *studentIdentityStoreStub) GetByID(context.Context, domain.StudentID) (domain.Student, error) {
	if s.err != nil {
		return domain.Student{}, s.err
	}
	return s.ensured, nil
}

func (s *studentIdentityStoreStub) GetByTelegramID(context.Context, domain.TelegramUserID) (domain.Student, error) {
	if s.err != nil {
		return domain.Student{}, s.err
	}
	return s.ensured, nil
}

func (s *studentIdentityStoreStub) UpdateProfile(context.Context, domain.UpdateStudentProfile) (domain.Student, error) {
	if s.err != nil {
		return domain.Student{}, s.err
	}
	return s.ensured, nil
}

func TestEnsureByTelegramIDNormalizesDisplayName(t *testing.T) {
	store := &studentIdentityStoreStub{
		ensured: domain.Student{ID: 8, TelegramID: 42, DisplayName: "Ada"},
	}
	service := NewStudentIdentityService(store)

	student, err := service.EnsureByTelegramID(context.Background(), domain.EnsureStudent{
		TelegramID:  42,
		DisplayName: "  Ada  ",
	})
	if err != nil {
		t.Fatalf("EnsureByTelegramID() error = %v", err)
	}
	if student.ID != 8 {
		t.Fatalf("student ID = %d, want 8", student.ID)
	}
}

func TestEnsureByTelegramIDRejectsInvalidIdentity(t *testing.T) {
	service := NewStudentIdentityService(&studentIdentityStoreStub{})
	for _, params := range []domain.EnsureStudent{
		{TelegramID: 0, DisplayName: "Ada"},
		{TelegramID: 42, DisplayName: "  "},
	} {
		if _, err := service.EnsureByTelegramID(context.Background(), params); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("EnsureByTelegramID(%+v) error = %v, want ErrInvalidInput", params, err)
		}
	}
}
