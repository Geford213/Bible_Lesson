package api

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/domain"
)

// NewStudentCourseModePolicyReader exposes the application capability as a
// stable, transport-neutral contract for peer modules.
func NewStudentCourseModePolicyReader(
	service *application.CourseModePolicyService,
) StudentCourseModePolicyReader {
	if service == nil {
		return nil
	}
	return &studentCourseModePolicyFacade{service: service}
}

type studentCourseModePolicyFacade struct {
	service *application.CourseModePolicyService
}

var _ StudentCourseModePolicyReader = (*studentCourseModePolicyFacade)(nil)

func (f *studentCourseModePolicyFacade) GetForStudent(
	ctx context.Context,
	studentID int64,
) (CourseModePolicy, error) {
	if f == nil || f.service == nil {
		return "", ErrInvalidState
	}
	if studentID <= 0 {
		return "", ErrInvalidInput
	}
	policy, err := f.service.GetForStudent(ctx, domain.StudentID(studentID))
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidStudentID):
			return "", ErrInvalidInput
		case errors.Is(err, domain.ErrInvalidState):
			return "", ErrInvalidState
		case errors.Is(err, domain.ErrInvalidCourseModePolicy):
			return "", ErrInvalidCourseModePolicy
		default:
			return "", err
		}
	}
	return CourseModePolicy(policy), nil
}
