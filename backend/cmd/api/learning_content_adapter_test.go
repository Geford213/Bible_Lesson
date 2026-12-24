package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type catalogAPIStub struct {
	courses    []contentcatalogapi.Course
	course     contentcatalogapi.Course
	lessons    []contentcatalogapi.Lesson
	lesson     contentcatalogapi.Lesson
	categories []contentcatalogapi.CourseCategory
	err        error
}

func (s *catalogAPIStub) ListCourses(context.Context) ([]contentcatalogapi.Course, error) {
	return s.courses, s.err
}
func (s *catalogAPIStub) GetCourse(context.Context, int64) (contentcatalogapi.Course, error) {
	return s.course, s.err
}
func (s *catalogAPIStub) ListCourseLessons(context.Context, int64) ([]contentcatalogapi.Lesson, error) {
	return s.lessons, s.err
}
func (s *catalogAPIStub) GetLesson(context.Context, int64) (contentcatalogapi.Lesson, error) {
	return s.lesson, s.err
}
func (s *catalogAPIStub) GetLessonInCourse(context.Context, int64, int64) (contentcatalogapi.Lesson, error) {
	return s.lesson, s.err
}
func (s *catalogAPIStub) GetLessonDetail(context.Context, int64) (contentcatalogapi.LessonDetail, error) {
	return contentcatalogapi.LessonDetail{}, s.err
}
func (s *catalogAPIStub) GetLessonDetailInCourse(context.Context, int64, int64) (contentcatalogapi.LessonDetail, error) {
	return contentcatalogapi.LessonDetail{}, s.err
}
func (s *catalogAPIStub) ListCourseCategories(context.Context) ([]contentcatalogapi.CourseCategory, error) {
	return s.categories, s.err
}

type learningContentAPIStub struct {
	version           contentcatalogapi.LessonVersion
	questions         []contentcatalogapi.LearningQuestion
	err               error
	requestedLessonID int64
	requestedVersion  int64
	questionsVersion  int64
}

func (s *learningContentAPIStub) GetPublishedCourseByID(context.Context, int64) (contentcatalogapi.Course, error) {
	return contentcatalogapi.Course{}, s.err
}
func (s *learningContentAPIStub) ListPublishedCourseLessons(context.Context, int64) ([]contentcatalogapi.CourseLesson, error) {
	return nil, s.err
}
func (s *learningContentAPIStub) GetLessonVersionByID(
	_ context.Context,
	lessonID, versionID int64,
) (contentcatalogapi.LessonVersion, error) {
	s.requestedLessonID, s.requestedVersion = lessonID, versionID
	return s.version, s.err
}
func (s *learningContentAPIStub) ListQuestionsForVersion(
	_ context.Context,
	versionID int64,
) ([]contentcatalogapi.LearningQuestion, error) {
	s.questionsVersion = versionID
	return s.questions, s.err
}

func TestLearningContentAdapterMapsPublicAPIDTOsToLearningTypes(t *testing.T) {
	explanation := "Пояснение"
	note := "Служебная заметка"
	translation := "Синодальный"
	passageText := "Текст отрывка"
	sourceNote := "Источник"
	createdAt := time.Unix(1, 0).UTC()
	updatedAt := time.Unix(2, 0).UTC()
	reader := &learningContentAPIStub{
		version: contentcatalogapi.LessonVersion{
			ID: 8, LessonID: 3, VersionNumber: 1, Title: "Архивная версия",
			Status: "archived", CreatedAt: createdAt,
		},
		questions: []contentcatalogapi.LearningQuestion{{
			ID: 11, LessonVersionID: 8, QuestionNumber: 1, Prompt: "Вопрос?",
			ExpectedAnswer: "Ответ", AnswerType: "single_choice", ExpectedExplanation: &explanation,
			Note:           &note,
			Options:        []contentcatalogapi.QuestionOption{{ID: 12, Key: "A", Text: "Да", IsCorrect: true}},
			Criteria:       []contentcatalogapi.QuestionCriterion{{Key: "meaning", Description: "Смысл", Weight: 1, Required: true}},
			CommonMistakes: []contentcatalogapi.CommonMistake{{Text: "Ошибка", Explanation: "Почему неверно"}},
			BiblePassages: []contentcatalogapi.BiblePassage{{
				ID: 13, BookName: "Бытие", Chapter: 1, StartVerse: 1, EndVerse: 2,
				TranslationName: &translation, PassageText: &passageText, SourceNote: &sourceNote,
			}},
			CreatedAt: createdAt, UpdatedAt: updatedAt,
		}},
	}
	adapter := newLearningContentAdapter(&catalogAPIStub{}, reader)

	version, err := adapter.GetLessonVersionByID(context.Background(), 3, 8)
	if err != nil {
		t.Fatalf("GetLessonVersionByID(): %v", err)
	}
	if version.ID != 8 || version.LessonID != 3 || version.Status != "archived" ||
		reader.requestedLessonID != 3 || reader.requestedVersion != 8 {
		t.Fatalf("exact archived version metadata was not adapted: version=%+v request=(%d,%d)",
			version, reader.requestedLessonID, reader.requestedVersion)
	}
	questions, err := adapter.ListQuestionsForVersion(context.Background(), 8)
	if err != nil {
		t.Fatalf("ListQuestionsForVersion(): %v", err)
	}
	if reader.questionsVersion != 8 || len(questions) != 1 {
		t.Fatalf("questions lookup did not use frozen version ID: version=%d questions=%+v",
			reader.questionsVersion, questions)
	}
	question := questions[0]
	if question.ID != 11 || question.LessonVersionID != 8 ||
		question.ExpectedAnswer != "Ответ" || question.AnswerType != "single_choice" ||
		question.ExpectedExplanation == nil || *question.ExpectedExplanation != explanation ||
		question.Note == nil || *question.Note != note ||
		len(question.Options) != 1 || !question.Options[0].IsCorrect ||
		len(question.Criteria) != 1 || question.Criteria[0].Key != "meaning" ||
		len(question.CommonMistakes) != 1 || question.CommonMistakes[0].Text != "Ошибка" ||
		len(question.BiblePassages) != 1 ||
		question.BiblePassages[0].TranslationName == nil ||
		*question.BiblePassages[0].TranslationName != translation ||
		question.BiblePassages[0].PassageText == nil ||
		*question.BiblePassages[0].PassageText != passageText ||
		question.BiblePassages[0].SourceNote == nil ||
		*question.BiblePassages[0].SourceNote != sourceNote ||
		!question.CreatedAt.Equal(createdAt) || !question.UpdatedAt.Equal(updatedAt) {
		t.Fatalf("question API DTO was not fully adapted: %+v", question)
	}
	if question.ExpectedExplanation == reader.questions[0].ExpectedExplanation ||
		question.BiblePassages[0].TranslationName == reader.questions[0].BiblePassages[0].TranslationName {
		t.Fatal("adapter must clone pointer fields")
	}
}

func TestLearningContentAdapterMapsCatalogDTOsIntoLegacyLearningStore(t *testing.T) {
	publishedAt := time.Unix(100, 0).UTC()
	description := "Course description"
	catalog := &catalogAPIStub{
		courses: []contentcatalogapi.Course{{
			ID: 31, CategoryID: 4, CategoryTitle: "Основы", Slug: "foundations",
			Title: "Курс", Description: &description, Status: "published",
			PublishedAt: &publishedAt, LessonCount: 2,
		}},
		course: contentcatalogapi.Course{
			ID: 31, CategoryID: 4, CategoryTitle: "Основы", Slug: "foundations",
			Title: "Курс", Description: &description, Status: "published",
			PublishedAt: &publishedAt, LessonCount: 2,
		},
		lessons: []contentcatalogapi.Lesson{{
			ID: 50, CourseID: 31, CourseTitle: "Курс", Position: 1,
			LessonVersionID: 80, VersionNumber: 3, Title: "Урок",
			Description: &description, PublishedAt: &publishedAt, QuestionCount: 4,
		}},
		lesson: contentcatalogapi.Lesson{
			ID: 50, CourseID: 31, CourseTitle: "Курс", Position: 1,
			LessonVersionID: 80, VersionNumber: 3, Title: "Урок",
			Description: &description, PublishedAt: &publishedAt, QuestionCount: 4,
		},
		categories: []contentcatalogapi.CourseCategory{{ID: 4, Title: "Основы", SortOrder: 1, CourseCount: 1}},
	}
	adapter := newLearningContentAdapter(catalog, &learningContentAPIStub{})

	courses, err := adapter.ListPublishedCourses(context.Background())
	if err != nil || len(courses) != 1 || courses[0].ID != 31 ||
		courses[0].Description == nil || *courses[0].Description != description ||
		courses[0].PublishedAt == nil || !courses[0].PublishedAt.Equal(publishedAt) {
		t.Fatalf("ListPublishedCourses() = %+v, err=%v", courses, err)
	}
	course, err := adapter.GetPublishedCourseByID(context.Background(), 31)
	if err != nil || course.ID != 31 || course.CategoryTitle != "Основы" {
		t.Fatalf("GetPublishedCourseByID() = %+v, err=%v", course, err)
	}
	lessons, err := adapter.ListPublishedLessonsByCourseID(context.Background(), 31)
	if err != nil || len(lessons) != 1 || lessons[0].ID != 50 ||
		lessons[0].LessonVersionID != 80 || lessons[0].Position != 1 {
		t.Fatalf("ListPublishedLessonsByCourseID() = %+v, err=%v", lessons, err)
	}
	lesson, err := adapter.GetPublishedLessonByID(context.Background(), 50)
	if err != nil || lesson.ID != 50 || lesson.LessonVersionID != 80 {
		t.Fatalf("GetPublishedLessonByID() = %+v, err=%v", lesson, err)
	}
	lesson, err = adapter.GetPublishedLessonInCourse(context.Background(), 31, 50)
	if err != nil || lesson.ID != 50 || lesson.CourseID != 31 {
		t.Fatalf("GetPublishedLessonInCourse() = %+v, err=%v", lesson, err)
	}
	categories, err := adapter.ListPublishedCourseCategories(context.Background())
	if err != nil || len(categories) != 1 || categories[0].ID != 4 ||
		categories[0].Title != "Основы" || categories[0].CourseCount != 1 {
		t.Fatalf("ListPublishedCourseCategories() = %+v, err=%v", categories, err)
	}
}

func TestLearningContentAdapterMapsPublicAPIErrors(t *testing.T) {
	tests := []struct {
		name string
		api  error
		want error
	}{
		{name: "not found", api: contentcatalogapi.ErrNotFound, want: domain.ErrNotFound},
		{name: "conflict", api: contentcatalogapi.ErrConflict, want: domain.ErrConflict},
		{name: "invalid input", api: contentcatalogapi.ErrInvalidInput, want: domain.ErrInvalidInput},
		{name: "invalid state", api: contentcatalogapi.ErrInvalidState, want: domain.ErrInvalidState},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adapter := newLearningContentAdapter(&catalogAPIStub{err: test.api}, &learningContentAPIStub{})
			_, err := adapter.GetPublishedCourseByID(context.Background(), 31)
			if !errors.Is(err, test.want) {
				t.Fatalf("catalog error=%v, want errors.Is(_, %v)", err, test.want)
			}
			adapter = newLearningContentAdapter(&catalogAPIStub{}, &learningContentAPIStub{err: test.api})
			_, err = adapter.GetLessonVersionByID(context.Background(), 3, 8)
			if !errors.Is(err, test.want) {
				t.Fatalf("learning content error=%v, want errors.Is(_, %v)", err, test.want)
			}
			if !errors.Is(err, test.api) {
				t.Fatalf("API error identity was lost: %v", err)
			}
		})
	}
}

func TestLearningContentAdapterRejectsNilDependencies(t *testing.T) {
	var adapter *learningContentAdapter
	if _, err := adapter.GetLessonVersionByID(context.Background(), 3, 8); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("nil adapter error=%v, want ErrInvalidState", err)
	}
	adapter = newLearningContentAdapter(nil, nil)
	if _, err := adapter.ListPublishedCourses(context.Background()); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("nil catalog error=%v, want ErrInvalidState", err)
	}
	if _, err := adapter.ListQuestionsForVersion(context.Background(), 8); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("nil reader error=%v, want ErrInvalidState", err)
	}
}

var (
	_ service.CatalogStore         = (*learningContentAdapter)(nil)
	_ service.QuestionStore        = (*learningContentAdapter)(nil)
	_ service.LearningContentStore = (*learningContentAdapter)(nil)
)
