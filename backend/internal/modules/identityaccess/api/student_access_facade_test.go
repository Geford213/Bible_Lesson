package api

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type studentAccessFacadeRepositoryStub struct {
	checkErr  error
	ensureErr error
}

func (stub *studentAccessFacadeRepositoryStub) CheckActiveStudent(context.Context, domain.StudentID) error {
	return stub.checkErr
}

func (stub *studentAccessFacadeRepositoryStub) EnsureActiveStudent(context.Context, domain.StudentID) error {
	return stub.ensureErr
}

func TestStudentAccessFacadeMapsStableErrors(t *testing.T) {
	repository := &studentAccessFacadeRepositoryStub{checkErr: domain.ErrStudentInactive}
	facade := NewStudentAccessFacade(application.NewStudentAccessService(repository))

	if err := facade.CheckActiveStudent(context.Background(), 19); !errors.Is(err, ErrStudentInactive) {
		t.Fatalf("CheckActiveStudent() error = %v, want ErrStudentInactive", err)
	}

	repository.checkErr = domain.ErrNotFound
	if err := facade.CheckActiveStudent(context.Background(), 19); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CheckActiveStudent() error = %v, want ErrNotFound", err)
	}

	repository.ensureErr = domain.ErrInvalidState
	if err := facade.EnsureActiveStudent(context.Background(), 19); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("EnsureActiveStudent() error = %v, want ErrInvalidState", err)
	}
}

func TestStudentAccessFacadeRejectsInvalidIDsBeforeRepository(t *testing.T) {
	repository := &studentAccessFacadeRepositoryStub{}
	facade := NewStudentAccessFacade(application.NewStudentAccessService(repository))

	if err := facade.CheckActiveStudent(context.Background(), 0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("CheckActiveStudent(0) error = %v, want ErrInvalidInput", err)
	}
	if err := facade.EnsureActiveStudent(context.Background(), -1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("EnsureActiveStudent(-1) error = %v, want ErrInvalidInput", err)
	}
}
