package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/domain"
)

type courseModePolicyRepositoryStub struct {
	policy domain.CourseModePolicy
	err    error
	id     domain.StudentID
	ctx    context.Context
}

func (stub *courseModePolicyRepositoryStub) GetForStudent(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.CourseModePolicy, error) {
	stub.ctx = ctx
	stub.id = studentID
	return stub.policy, stub.err
}

func TestCourseModePolicyServiceDelegatesAndValidatesPolicy(t *testing.T) {
	ctx := context.WithValue(context.Background(), struct{}{}, "ambient-student-uow")
	repository := &courseModePolicyRepositoryStub{policy: domain.CourseModePolicyCuratorOnly}
	service := NewCourseModePolicyService(repository)

	policy, err := service.GetForStudent(ctx, 71)
	if err != nil || policy != domain.CourseModePolicyCuratorOnly {
		t.Fatalf("GetForStudent() = %q, %v; want curator_only, nil", policy, err)
	}
	if repository.ctx != ctx || repository.id != 71 {
		t.Fatalf("repository received context/id %v/%d, want original context/71", repository.ctx, repository.id)
	}

	repository.policy = "unknown"
	if _, err := service.GetForStudent(ctx, 71); !errors.Is(err, domain.ErrInvalidCourseModePolicy) {
		t.Fatalf("invalid repository policy error = %v, want ErrInvalidCourseModePolicy", err)
	}
}

func TestCourseModePolicyServiceRejectsInvalidStudentID(t *testing.T) {
	repository := &courseModePolicyRepositoryStub{policy: domain.CourseModePolicyChoice}
	service := NewCourseModePolicyService(repository)

	if _, err := service.GetForStudent(context.Background(), 0); !errors.Is(err, domain.ErrInvalidStudentID) {
		t.Fatalf("GetForStudent(0) error = %v, want ErrInvalidStudentID", err)
	}
	if repository.id != 0 {
		t.Fatalf("invalid student ID reached repository: %d", repository.id)
	}
}
