package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
)

type Store interface {
	EnsureStudentAssigned(context.Context, int64) error
	AssignStudentCurator(context.Context, int64, int64, int64) error
	EndStudentCuratorAssignment(context.Context, int64, int64) error
	ListReviewQueue(context.Context, int64) ([]domain.ReviewQueueItem, error)
	ListCourseLessons(context.Context, int64, int64, int64) (domain.CourseAccess, error)
	ListLessonAnswers(context.Context, int64, int64, int64, int64) ([]domain.CuratorAnswer, error)
	ApproveLesson(context.Context, int64, int64, int64, int64) (int, error)
	ReviewAttempt(context.Context, domain.ReviewCommand) (domain.Review, error)
	AssignStudentByReferral(context.Context, int64, string) (domain.ReferralAssignmentResult, error)
	AssignStudentByLessonReferral(context.Context, int64, string) (domain.LessonReferralAssignmentResult, error)
}
type CoordinatorAssigner interface {
	EnsureCourseCoordinator(context.Context, int64) (domain.Coordinator, error)
}
type ConversationChangePublisher interface{ PublishConversationChanged() }
