package api

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/domain"
)

type courseModePolicyRepositoryStub struct {
	policy domain.CourseModePolicy
	err    error
}

func (stub *courseModePolicyRepositoryStub) GetForStudent(
	context.Context,
	domain.StudentID,
) (domain.CourseModePolicy, error) {
	return stub.policy, stub.err
}

func TestStudentCourseModePolicyFacadeExposesPublicValues(t *testing.T) {
	service := application.NewCourseModePolicyService(&courseModePolicyRepositoryStub{
		policy: domain.CourseModePolicyCuratorOnly,
	})
	facade := NewStudentCourseModePolicyReader(service)

	policy, err := facade.GetForStudent(context.Background(), 19)
	if err != nil || policy != CourseModePolicyCuratorOnly {
		t.Fatalf("GetForStudent() = %q, %v; want curator_only, nil", policy, err)
	}
}

func TestStudentCourseModePolicyFacadeMapsInvalidAndStoragePolicies(t *testing.T) {
	facade := NewStudentCourseModePolicyReader(application.NewCourseModePolicyService(
		&courseModePolicyRepositoryStub{policy: "invalid"},
	))
	if _, err := facade.GetForStudent(context.Background(), 19); !errors.Is(err, ErrInvalidCourseModePolicy) {
		t.Fatalf("invalid stored policy error = %v, want ErrInvalidCourseModePolicy", err)
	}

	if _, err := facade.GetForStudent(context.Background(), 0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("GetForStudent(0) error = %v, want ErrInvalidInput", err)
	}
}
