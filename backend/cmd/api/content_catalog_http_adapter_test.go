package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	legacy "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/httpserver"
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

type catalogUseCaseStub struct {
	contentCatalogCatalogUseCases
	courses []contentdomain.Course
	detail  contentdomain.LessonDetail
	err     error
}

func (s *catalogUseCaseStub) ListCourses(context.Context) ([]contentdomain.Course, error) {
	return s.courses, s.err
}

func (s *catalogUseCaseStub) GetLessonDetail(context.Context, int64) (contentdomain.LessonDetail, error) {
	return s.detail, s.err
}

type authoringUseCaseStub struct {
	contentCatalogAuthoringUseCases
	questions      []contentdomain.LessonQuestion
	questionParams contentdomain.CreateQuestionParams
	err            error
}

func (s *authoringUseCaseStub) ListQuestionsForStaffVersion(context.Context, int64) ([]contentdomain.LessonQuestion, error) {
	return s.questions, s.err
}

func (s *authoringUseCaseStub) CreateQuestion(_ context.Context, params contentdomain.CreateQuestionParams) (contentdomain.LessonQuestion, error) {
	s.questionParams = params
	return contentdomain.LessonQuestion{ID: 22, LessonVersionID: params.LessonVersionID}, s.err
}

func TestContentCatalogHTTPAdapterKeepsExistingPublicRouteJSON(t *testing.T) {
	publishedAt := time.Unix(500, 0).UTC()
	stub := &catalogUseCaseStub{courses: []contentdomain.Course{{
		ID: 31, Slug: "foundations", CategoryID: 4, CategoryTitle: "Основы",
		Title: "Основы веры", Description: contentCatalogTestStringPointer("Описание"),
		Status: contentdomain.CourseStatusPublished, PublishedAt: &publishedAt, LessonCount: 6,
	}}}
	adapter := newContentCatalogHTTPAdapter(stub, nil)
	handler := httpserver.NewHandler(nil, nil, adapter)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/courses", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/courses status=%d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var response struct {
		Courses []map[string]any `json:"courses"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode existing course response: %v", err)
	}
	if len(response.Courses) != 1 ||
		response.Courses[0]["id"] != float64(31) ||
		response.Courses[0]["slug"] != "foundations" ||
		response.Courses[0]["category_title"] != "Основы" ||
		response.Courses[0]["title"] != "Основы веры" ||
		response.Courses[0]["lesson_count"] != float64(6) {
		t.Fatalf("public route JSON contract changed: %+v", response)
	}
}

func TestContentCatalogHTTPAdapterPreservesCatalogDTOs(t *testing.T) {
	publishedAt := time.Unix(100, 0).UTC()
	description := "Описание"
	expectedExplanation := "Пояснение"
	translation := "Синодальный перевод"
	source := contentdomain.LessonDetail{
		Lesson: contentdomain.Lesson{
			ID: 10, CourseID: 5, CourseTitle: "Курс", Position: 2,
			LessonVersionID: 15, VersionNumber: 3, Title: "Урок",
			Description: &description, PublishedAt: &publishedAt, QuestionCount: 1,
		},
		Questions: []contentdomain.LessonQuestion{{
			ID: 20, LessonVersionID: 15, QuestionNumber: 1, Prompt: "Вопрос?",
			ExpectedAnswer: "Ответ", ExpectedExplanation: &expectedExplanation,
			AnswerType: contentdomain.AnswerTypeSingleChoice,
			Options:    []contentdomain.QuestionOption{{ID: 21, Key: "A", Text: "Да", IsCorrect: true}},
			BiblePassages: []contentdomain.BiblePassage{{
				ID: 30, BookName: "Бытие", Chapter: 1, StartVerse: 1, EndVerse: 2,
				TranslationName: &translation,
			}},
		}},
	}
	adapter := newContentCatalogHTTPAdapter(&catalogUseCaseStub{detail: source}, nil)

	got, err := adapter.GetLessonDetail(context.Background(), 10)
	if err != nil {
		t.Fatalf("GetLessonDetail(): %v", err)
	}
	if got.Lesson.ID != source.Lesson.ID || got.Lesson.LessonVersionID != source.Lesson.LessonVersionID ||
		got.Lesson.Description == nil || *got.Lesson.Description != description ||
		got.Lesson.PublishedAt == nil || !got.Lesson.PublishedAt.Equal(publishedAt) {
		t.Fatalf("lesson DTO mapping changed: %+v", got.Lesson)
	}
	if len(got.Questions) != 1 || got.Questions[0].ID != 20 ||
		got.Questions[0].ExpectedAnswer != "Ответ" ||
		got.Questions[0].ExpectedExplanation == nil ||
		*got.Questions[0].ExpectedExplanation != expectedExplanation ||
		len(got.Questions[0].Options) != 1 || !got.Questions[0].Options[0].IsCorrect ||
		len(got.Questions[0].BiblePassages) != 1 ||
		got.Questions[0].BiblePassages[0].TranslationName == nil ||
		*got.Questions[0].BiblePassages[0].TranslationName != translation {
		t.Fatalf("question DTO mapping changed: %+v", got.Questions)
	}
}

func TestContentCatalogHTTPAdapterPreservesStaffQuestionProjection(t *testing.T) {
	explanation := "Разъяснение"
	translation := "Синодальный"
	source := contentdomain.LessonQuestion{
		ID: 8, LessonVersionID: 9, QuestionNumber: 2, Prompt: "Что?",
		ExpectedAnswer: "Ответ", ExpectedExplanation: &explanation, Note: &explanation,
		AnswerType:     contentdomain.AnswerTypeMultipleChoice,
		Options:        []contentdomain.QuestionOption{{ID: 11, Key: "A", Text: "Да", IsCorrect: true}},
		Criteria:       []contentdomain.QuestionCriterion{{Key: "meaning", Description: "Смысл", Weight: 1, Required: true}},
		CommonMistakes: []contentdomain.CommonMistake{{Text: "Ошибка", Explanation: "Пояснение"}},
		BiblePassages: []contentdomain.BiblePassage{{
			ID: 12, BookName: "Иоанна", Chapter: 17, StartVerse: 17, EndVerse: 17,
			TranslationName: &translation, PassageText: &explanation, SourceNote: &explanation,
		}},
	}
	adapter := newContentCatalogHTTPAdapter(nil, &authoringUseCaseStub{questions: []contentdomain.LessonQuestion{source}})

	got, err := adapter.ListQuestionsForStaffVersion(context.Background(), 9)
	if err != nil {
		t.Fatalf("ListQuestionsForStaffVersion(): %v", err)
	}
	if len(got) != 1 || got[0].ExpectedAnswer != source.ExpectedAnswer ||
		got[0].ExpectedExplanation == nil || *got[0].ExpectedExplanation != explanation ||
		got[0].Note == nil || *got[0].Note != explanation ||
		len(got[0].Criteria) != 1 || got[0].Criteria[0].Key != "meaning" ||
		len(got[0].CommonMistakes) != 1 || got[0].CommonMistakes[0].Text != "Ошибка" ||
		len(got[0].BiblePassages) != 1 || got[0].BiblePassages[0].SourceNote == nil ||
		*got[0].BiblePassages[0].SourceNote != explanation {
		t.Fatalf("staff DTO lost internal authoring materials: %+v", got)
	}
}

func TestContentCatalogHTTPAdapterMapsQuestionInputs(t *testing.T) {
	required := true
	translation := "Синодальный"
	passageText := "Текст"
	sourceNote := "Источник"
	stub := &authoringUseCaseStub{}
	adapter := newContentCatalogHTTPAdapter(nil, stub)
	_, err := adapter.CreateQuestion(context.Background(), legacy.CreateQuestionParams{
		LessonVersionID: 77, QuestionNumber: 3, Prompt: " Вопрос ",
		ExpectedAnswer: " Ответ ", AnswerType: "text",
		ExpectedExplanation: contentCatalogTestStringPointer("Пояснение"), Note: contentCatalogTestStringPointer("Пометка"),
		CreatedByStaffID: 19,
		Criteria: []legacy.QuestionCriterionInput{{
			Key: "meaning", Description: "Смысл", Weight: 2, Required: &required,
		}},
		CommonMistakes: []legacy.CommonMistake{{Text: "Ошибка", Explanation: "Почему неверно"}},
		BiblePassages: []legacy.BiblePassageInput{{
			BookName: "Иоанна", Chapter: 17, StartVerse: 17, EndVerse: 17,
			TranslationName: &translation, PassageText: &passageText, SourceNote: &sourceNote,
		}},
	})
	if err != nil {
		t.Fatalf("CreateQuestion(): %v", err)
	}
	got := stub.questionParams
	if got.LessonVersionID != 77 || got.CreatedByStaffID != 19 ||
		len(got.Criteria) != 1 || got.Criteria[0].Required == nil || !*got.Criteria[0].Required ||
		len(got.CommonMistakes) != 1 || len(got.BiblePassages) != 1 ||
		got.BiblePassages[0].SourceNote == nil || *got.BiblePassages[0].SourceNote != sourceNote {
		t.Fatalf("legacy question input was not mapped to module command: %+v", got)
	}
}

func TestContentCatalogHTTPAdapterMapsDomainErrorsForExistingHandlers(t *testing.T) {
	err := mapContentCatalogApplicationError(contentdomain.ErrNotFound)
	if !errors.Is(err, legacy.ErrNotFound) {
		t.Fatalf("not-found error = %v, want legacy ErrNotFound", err)
	}
	err = mapContentCatalogApplicationError(contentdomain.ErrInvalidContent)
	if !errors.Is(err, legacy.ErrInvalidInput) {
		t.Fatalf("invalid-content error = %v, want legacy ErrInvalidInput", err)
	}
	if err := mapContentCatalogApplicationError(nil); err != nil {
		t.Fatalf("nil error mapping = %v, want nil", err)
	}
}

func contentCatalogTestStringPointer(value string) *string {
	return &value
}
