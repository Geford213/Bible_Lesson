package postgres

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/ports"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
)

// StudentCourseModePolicyRepository reads the Referrals-owned sparse override
// table through the ambient student transaction. No nested transaction is
// opened; an absent override means the product default, Choice.
type StudentCourseModePolicyRepository struct{}

func NewStudentCourseModePolicyRepository() *StudentCourseModePolicyRepository {
	return &StudentCourseModePolicyRepository{}
}

var _ ports.StudentCourseModePolicyRepository = (*StudentCourseModePolicyRepository)(nil)

func (r *StudentCourseModePolicyRepository) GetForStudent(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.CourseModePolicy, error) {
	if r == nil || ctx == nil || !studentID.IsValid() {
		return "", domain.ErrInvalidStudentID
	}
	executor, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx)
	if !ok || executor == nil || scopedStudentID != int64(studentID) {
		return "", domain.ErrInvalidState
	}

	var value string
	err := executor.QueryRow(ctx,
		"SELECT course_mode_policy FROM public.student_course_mode_policies WHERE student_id = $1",
		int64(studentID),
	).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CourseModePolicyChoice, nil
	}
	if err != nil {
		return "", err
	}

	policy := domain.CourseModePolicy(value)
	if !policy.IsValid() || policy == domain.CourseModePolicyChoice {
		return "", domain.ErrInvalidCourseModePolicy
	}
	return policy, nil
}
