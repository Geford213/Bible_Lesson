package application

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
)

// CatalogService orchestrates learner-facing, published-only catalog queries.
// It contains no transport concerns and depends only on the module read port.
type CatalogService struct {
	reader ports.CatalogReader
}

func NewCatalogService(reader ports.CatalogReader) *CatalogService {
	return &CatalogService{reader: reader}
}

func (s *CatalogService) ListCourses(ctx context.Context) ([]domain.Course, error) {
	return s.reader.ListPublishedCourses(ctx)
}

func (s *CatalogService) ListCourseCategories(ctx context.Context) ([]domain.CourseCategory, error) {
	return s.reader.ListPublishedCourseCategories(ctx)
}

func (s *CatalogService) GetCourse(ctx context.Context, courseID int64) (domain.Course, error) {
	return s.reader.GetPublishedCourseByID(ctx, courseID)
}

func (s *CatalogService) ListCourseLessons(ctx context.Context, courseID int64) ([]domain.Lesson, error) {
	return s.reader.ListPublishedLessonsByCourseID(ctx, courseID)
}

// GetLessonInCourse returns published lesson metadata without loading questions.
func (s *CatalogService) GetLessonInCourse(ctx context.Context, courseID, lessonID int64) (domain.Lesson, error) {
	return s.reader.GetPublishedLessonInCourse(ctx, courseID, lessonID)
}

// GetLesson returns published lesson metadata without loading questions.
func (s *CatalogService) GetLesson(ctx context.Context, lessonID int64) (domain.Lesson, error) {
	return s.reader.GetPublishedLessonByID(ctx, lessonID)
}

func (s *CatalogService) GetLessonDetailInCourse(ctx context.Context, courseID, lessonID int64) (domain.LessonDetail, error) {
	lesson, err := s.reader.GetPublishedLessonInCourse(ctx, courseID, lessonID)
	if err != nil {
		return domain.LessonDetail{}, err
	}
	questions, err := s.reader.ListQuestionsForVersion(ctx, lesson.LessonVersionID)
	if err != nil {
		return domain.LessonDetail{}, err
	}
	return domain.LessonDetail{Lesson: lesson, Questions: questions}, nil
}

func (s *CatalogService) GetLessonDetail(ctx context.Context, lessonID int64) (domain.LessonDetail, error) {
	lesson, err := s.reader.GetPublishedLessonByID(ctx, lessonID)
	if err != nil {
		return domain.LessonDetail{}, err
	}
	questions, err := s.reader.ListQuestionsForVersion(ctx, lesson.LessonVersionID)
	if err != nil {
		return domain.LessonDetail{}, err
	}
	return domain.LessonDetail{Lesson: lesson, Questions: questions}, nil
}

