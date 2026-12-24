package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/domain"
)

// StudentCourseModePolicyRepository reads referral-derived mode restrictions.
// Reads participate in the caller's student-scoped Unit of Work.
type StudentCourseModePolicyRepository interface {
	GetForStudent(context.Context, domain.StudentID) (domain.CourseModePolicy, error)
}
