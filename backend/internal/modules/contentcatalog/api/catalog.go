package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
)

// Catalog is the stable learner-facing Content Catalog contract. It exposes
// module-owned DTOs and errors rather than internal domain or persistence types.
type Catalog interface {
	ListCourses(context.Context) ([]Course, error)
	GetCourse(context.Context, int64) (Course, error)
	ListCourseLessons(context.Context, int64) ([]Lesson, error)
	GetLesson(context.Context, int64) (Lesson, error)
	GetLessonInCourse(context.Context, int64, int64) (Lesson, error)
	GetLessonDetail(context.Context, int64) (LessonDetail, error)
	GetLessonDetailInCourse(context.Context, int64, int64) (LessonDetail, error)
	ListCourseCategories(context.Context) ([]CourseCategory, error)
}

type catalogFacade struct {
	service *application.CatalogService
}

// NewCatalog adapts the application use cases to the public module contract.
func NewCatalog(service *application.CatalogService) Catalog {
	if service == nil {
		return nil
	}
	return &catalogFacade{service: service}
}

func (f *catalogFacade) ListCourses(ctx context.Context) ([]Course, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListCourses(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]Course, 0, len(values))
	for _, value := range values {
		result = append(result, mapCourse(value))
	}
	return result, nil
}

func (f *catalogFacade) GetCourse(ctx context.Context, courseID int64) (Course, error) {
	if f == nil || f.service == nil {
		return Course{}, ErrInvalidState
	}
	value, err := f.service.GetCourse(ctx, courseID)
	if err != nil {
		return Course{}, mapError(err)
	}
	return mapCourse(value), nil
}

func (f *catalogFacade) ListCourseLessons(ctx context.Context, courseID int64) ([]Lesson, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListCourseLessons(ctx, courseID)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]Lesson, 0, len(values))
	for _, value := range values {
		result = append(result, mapLesson(value))
	}
	return result, nil
}

func (f *catalogFacade) GetLesson(ctx context.Context, lessonID int64) (Lesson, error) {
	if f == nil || f.service == nil {
		return Lesson{}, ErrInvalidState
	}
	value, err := f.service.GetLesson(ctx, lessonID)
	if err != nil {
		return Lesson{}, mapError(err)
	}
	return mapLesson(value), nil
}

func (f *catalogFacade) GetLessonInCourse(ctx context.Context, courseID, lessonID int64) (Lesson, error) {
	if f == nil || f.service == nil {
		return Lesson{}, ErrInvalidState
	}
	value, err := f.service.GetLessonInCourse(ctx, courseID, lessonID)
	if err != nil {
		return Lesson{}, mapError(err)
	}
	return mapLesson(value), nil
}

func (f *catalogFacade) GetLessonDetail(ctx context.Context, lessonID int64) (LessonDetail, error) {
	if f == nil || f.service == nil {
		return LessonDetail{}, ErrInvalidState
	}
	value, err := f.service.GetLessonDetail(ctx, lessonID)
	if err != nil {
		return LessonDetail{}, mapError(err)
	}
	return mapLessonDetail(value), nil
}

func (f *catalogFacade) GetLessonDetailInCourse(
	ctx context.Context,
	courseID, lessonID int64,
) (LessonDetail, error) {
	if f == nil || f.service == nil {
		return LessonDetail{}, ErrInvalidState
	}
	value, err := f.service.GetLessonDetailInCourse(ctx, courseID, lessonID)
	if err != nil {
		return LessonDetail{}, mapError(err)
	}
	return mapLessonDetail(value), nil
}

func (f *catalogFacade) ListCourseCategories(ctx context.Context) ([]CourseCategory, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListCourseCategories(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]CourseCategory, 0, len(values))
	for _, value := range values {
		result = append(result, mapCourseCategory(value))
	}
	return result, nil
}

var _ Catalog = (*catalogFacade)(nil)
