package application

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
)

// LearningContentService exposes immutable published content to the Learning
// module. Learning continues to own course-run snapshots and student progress.
type LearningContentService struct {
	reader ports.LearningContentReader
}

func NewLearningContentService(reader ports.LearningContentReader) *LearningContentService {
	if reader == nil {
		return nil
	}
	return &LearningContentService{reader: reader}
}

func (s *LearningContentService) GetPublishedCourseByID(ctx context.Context, courseID int64) (domain.Course, error) {
	if s == nil || s.reader == nil {
		return domain.Course{}, domain.ErrInvalidState
	}
	return s.reader.GetPublishedCourseByID(ctx, courseID)
}

func (s *LearningContentService) ListPublishedCourseLessons(
	ctx context.Context,
	courseID int64,
) ([]domain.CourseLesson, error) {
	if s == nil || s.reader == nil {
		return nil, domain.ErrInvalidState
	}
	return s.reader.ListPublishedCourseLessons(ctx, courseID)
}

// GetPublishedCourseRunSnapshot returns the published course and its exact
// published lesson versions from one reader operation. The adapter owns the
// consistency boundary; this service does not compose independent reads.
func (s *LearningContentService) GetPublishedCourseRunSnapshot(
	ctx context.Context,
	courseID int64,
) (domain.Course, []domain.Lesson, error) {
	if s == nil || s.reader == nil {
		return domain.Course{}, nil, domain.ErrInvalidState
	}
	return s.reader.GetPublishedCourseRunSnapshot(ctx, courseID)
}

// GetLessonVersionByID returns the exact requested immutable version. Archived
// versions remain readable for existing course-run snapshots.
func (s *LearningContentService) GetLessonVersionByID(
	ctx context.Context,
	lessonID, versionID int64,
) (domain.LessonVersion, error) {
	if s == nil || s.reader == nil {
		return domain.LessonVersion{}, domain.ErrInvalidState
	}
	return s.reader.GetLessonVersionByID(ctx, lessonID, versionID)
}

func (s *LearningContentService) ListQuestionsForVersion(
	ctx context.Context,
	versionID int64,
) ([]domain.LessonQuestion, error) {
	if s == nil || s.reader == nil {
		return nil, domain.ErrInvalidState
	}
	return s.reader.ListQuestionsForVersion(ctx, versionID)
}
