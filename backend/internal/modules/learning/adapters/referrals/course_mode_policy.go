package referrals

import (
	"context"
	"errors"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	referralsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/api"
)

// CourseModePolicyReader adapts Referrals' public contract to Learning's
// domain policy while preserving the ambient transaction context.
type CourseModePolicyReader struct {
	reader referralsapi.StudentCourseModePolicyReader
}

func NewCourseModePolicyReader(
	reader referralsapi.StudentCourseModePolicyReader,
) *CourseModePolicyReader {
	if reader == nil {
		return nil
	}
	return &CourseModePolicyReader{reader: reader}
}

func (adapter *CourseModePolicyReader) GetCourseModePolicy(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.CourseModePolicy, error) {
	if adapter == nil || adapter.reader == nil {
		return "", domain.ErrInvalidState
	}
	if !studentID.IsValid() {
		return "", domain.ErrInvalidIdentifier
	}
	policy, err := adapter.reader.GetForStudent(ctx, int64(studentID))
	if err != nil {
		switch {
		case errors.Is(err, referralsapi.ErrInvalidInput):
			return "", fmt.Errorf("%w: %w", domain.ErrInvalidIdentifier, err)
		case errors.Is(err, referralsapi.ErrInvalidState):
			return "", fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
		case errors.Is(err, referralsapi.ErrInvalidCourseModePolicy):
			return "", fmt.Errorf("%w: %w", domain.ErrInvalidCourseModePolicy, err)
		default:
			return "", err
		}
	}
	parsed, err := domain.ParseCourseModePolicy(string(policy))
	if err != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrInvalidCourseModePolicy, err)
	}
	return parsed, nil
}

var _ ports.CourseModePolicyReader = (*CourseModePolicyReader)(nil)
