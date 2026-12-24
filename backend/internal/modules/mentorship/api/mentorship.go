package api

import (
	"context"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
)

// Mentorship is the public contract for curator assignment and review workflows.
type Mentorship interface {
	AssignCurator(context.Context, int64, int64, int64) error
	EndCuratorAssignment(context.Context, int64, int64) error
	ListReviewQueue(context.Context, int64) ([]domain.ReviewQueueItem, error)
	ListCourseLessons(context.Context, int64, int64, int64) (domain.CourseAccess, error)
	ListLessonAnswers(context.Context, int64, int64, int64, int64) ([]domain.CuratorAnswer, error)
	ApproveLesson(context.Context, int64, int64, int64, int64) (int, error)
	ReviewAttempt(context.Context, int64, int64, string, string) (domain.Review, error)
	EnsureCourseCoordinator(context.Context, int64) (domain.Coordinator, error)
	AssignStudentByReferral(context.Context, int64, string) (domain.ReferralAssignmentResult, error)
	AssignStudentByLessonReferral(context.Context, int64, string) (domain.LessonReferralAssignmentResult, error)
}

func NewMentorship(service *application.Service) Mentorship {
	if service == nil {
		return nil
	}
	return service
}

var _ Mentorship = (*application.Service)(nil)
