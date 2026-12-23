package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

type catalogReaderStub struct {
	course       domain.Course
	lesson       domain.Lesson
	categories   []domain.CourseCategory
	questions    []domain.LessonQuestion
	questionVer  int64
	lessonErr    error
	questionErr  error
}

func (s *catalogReaderStub) ListPublishedCourseCategories(context.Context) ([]domain.CourseCategory, error) {
	return s.categories, nil
}
func (s *catalogReaderStub) ListPublishedCourses(context.Context) ([]domain.Course, error) {
	return []domain.Course{s.course}, nil
}
func (s *catalogReaderStub) GetPublishedCourseByID(context.Context, int64) (domain.Course, error) {
	return s.course, nil
}
func (s *catalogReaderStub) ListPublishedLessonsByCourseID(context.Context, int64) ([]domain.Lesson, error) {
	return []domain.Lesson{s.lesson}, nil
}
func (s *catalogReaderStub) GetPublishedLessonByID(context.Context, int64) (domain.Lesson, error) {
	return s.lesson, s.lessonErr
}
func (s *catalogReaderStub) GetPublishedLessonInCourse(context.Context, int64, int64) (domain.Lesson, error) {
	return s.lesson, s.lessonErr
}
func (s *catalogReaderStub) ListQuestionsForVersion(_ context.Context, versionID int64) ([]domain.LessonQuestion, error) {
	s.questionVer = versionID
	return s.questions, s.questionErr
}

func TestCatalogServiceLoadsQuestionsFromResolvedPublishedVersion(t *testing.T) {
	reader := &catalogReaderStub{
		lesson: domain.Lesson{ID: 8, LessonVersionID: 31},
		questions: []domain.LessonQuestion{{ID: 99, LessonVersionID: 31}},
	}
	service := NewCatalogService(reader)

	detail, err := service.GetLessonDetailInCourse(context.Background(), 4, 8)
	if err != nil {
		t.Fatalf("get lesson detail: %v", err)
	}
	if detail.Lesson.ID != 8 || len(detail.Questions) != 1 || reader.questionVer != 31 {
		t.Fatalf("lesson details did not use the published version: detail=%+v version=%d", detail, reader.questionVer)
	}
}

func TestCatalogServiceDoesNotLoadQuestionsWhenLessonLookupFails(t *testing.T) {
	wantErr := errors.New("database unavailable")
	reader := &catalogReaderStub{lessonErr: wantErr}
	service := NewCatalogService(reader)

	_, err := service.GetLessonDetail(context.Background(), 8)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error=%v, want %v", err, wantErr)
	}
	if reader.questionVer != 0 {
		t.Fatalf("questions queried after lesson lookup failed: version=%d", reader.questionVer)
	}
}

func TestCatalogServiceListsOnlyReaderProvidedPublicCategories(t *testing.T) {
	reader := &catalogReaderStub{categories: []domain.CourseCategory{{ID: 1, Title: "Опубликованное"}}}
	categories, err := NewCatalogService(reader).ListCourseCategories(context.Background())
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	if len(categories) != 1 || categories[0].ID != 1 {
		t.Fatalf("unexpected categories: %+v", categories)
	}
}
