package application

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/ports"
)

// CourseModePolicyService exposes the referral-derived restriction to modules
// that need it when selecting a future course mode.
type CourseModePolicyService struct {
	policies ports.StudentCourseModePolicyRepository
}

func NewCourseModePolicyService(
	policies ports.StudentCourseModePolicyRepository,
) *CourseModePolicyService {
	return &CourseModePolicyService{policies: policies}
}

func (s *CourseModePolicyService) GetForStudent(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.CourseModePolicy, error) {
	if s == nil || s.policies == nil {
		return "", domain.ErrInvalidState
	}
	if !studentID.IsValid() {
		return "", domain.ErrInvalidStudentID
	}
	policy, err := s.policies.GetForStudent(ctx, studentID)
	if err != nil {
		return "", err
	}
	if !policy.IsValid() {
		return "", domain.ErrInvalidCourseModePolicy
	}
	return policy, nil
}
