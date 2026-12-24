package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type studentAccessRepositoryStub struct {
	checkErr  error
	ensureErr error
	checkedID domain.StudentID
	ensuredID domain.StudentID
	checkCtx  context.Context
	ensureCtx context.Context
}

func (stub *studentAccessRepositoryStub) CheckActiveStudent(
	ctx context.Context,
	studentID domain.StudentID,
) error {
	stub.checkCtx = ctx
	stub.checkedID = studentID
	return stub.checkErr
}

func (stub *studentAccessRepositoryStub) EnsureActiveStudent(
	ctx context.Context,
	studentID domain.StudentID,
) error {
	stub.ensureCtx = ctx
	stub.ensuredID = studentID
	return stub.ensureErr
}

func TestStudentAccessServiceDelegatesAdvisoryAndTransactionalChecks(t *testing.T) {
	ctx := context.WithValue(context.Background(), struct{}{}, "ambient")
	repository := &studentAccessRepositoryStub{}
	service := NewStudentAccessService(repository)

	if err := service.CheckActiveStudent(ctx, 71); err != nil {
		t.Fatalf("CheckActiveStudent() error = %v", err)
	}
	if repository.checkCtx != ctx || repository.checkedID != 71 {
		t.Fatalf("advisory check received context/id %v/%d, want same context/71", repository.checkCtx, repository.checkedID)
	}

	if err := service.EnsureActiveStudent(ctx, 71); err != nil {
		t.Fatalf("EnsureActiveStudent() error = %v", err)
	}
	if repository.ensureCtx != ctx || repository.ensuredID != 71 {
		t.Fatalf("transactional check received context/id %v/%d, want same context/71", repository.ensureCtx, repository.ensuredID)
	}
}

func TestStudentAccessServiceRejectsInvalidStudentIDs(t *testing.T) {
	repository := &studentAccessRepositoryStub{}
	service := NewStudentAccessService(repository)

	for _, studentID := range []domain.StudentID{0, -1} {
		if err := service.CheckActiveStudent(context.Background(), studentID); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("CheckActiveStudent(%d) error = %v, want ErrInvalidInput", studentID, err)
		}
		if err := service.EnsureActiveStudent(context.Background(), studentID); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("EnsureActiveStudent(%d) error = %v, want ErrInvalidInput", studentID, err)
		}
	}
	if repository.checkedID != 0 || repository.ensuredID != 0 {
		t.Fatalf("invalid IDs reached repository: checked=%d ensured=%d", repository.checkedID, repository.ensuredID)
	}
}
