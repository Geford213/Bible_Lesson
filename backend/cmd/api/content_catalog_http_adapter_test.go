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
	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
)

type catalogUseCaseStub struct {
	contentcatalogapi.Catalog
	courses []contentcatalogapi.Course
	detail  contentcatalogapi.LessonDetail
	err     error
}

func (s *catalogUseCaseStub) ListCourses(context.Context) ([]contentcatalogapi.Course, error) {
	return s.courses, s.err
}

func (s *catalogUseCaseStub) GetLessonDetail(context.Context, int64) (contentcatalogapi.LessonDetail, error) {
	return s.detail, s.err
}

type authoringUseCaseStub struct {
	contentcatalogapi.Authoring
	questions      []contentcatalogapi.StaffQuestion
	questionParams contentcatalogapi.CreateQuestionCommand
	err            error
}

func (s *authoringUseCaseStub) ListQuestionsForStaffVersion(context.Context, int64) ([]contentcatalogapi.StaffQuestion, error) {
	return s.questions, s.err
}

func (s *authoringUseCaseStub) CreateQuestion(_ context.Context, params contentcatalogapi.CreateQuestionCommand) (contentcatalogapi.StaffQuestion, error) {
	s.questionParams = params
	return contentcatalogapi.StaffQuestion{ID: 22, LessonVersionID: params.LessonVersionID}, s.err
}

func TestContentCatalogHTTPAdapterKeepsExistingPublicRouteJSON(t *testing.T) {
	publishedAt := time.Unix(500, 0).UTC()
	stub := &catalogUseCaseStub{courses: []contentcatalogapi.Course{{
		ID: 31, Slug: "foundations", CategoryID: 4, CategoryTitle: "Основы",
		Title: "Основы веры", Description: contentCatalogTestStringPointer("Описание"),
		Status: "published", PublishedAt: &publishedAt, LessonCount: 6,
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

func TestContentCatalogHTTPAdapterMapsLearnerSafeCatalogDTOs(t *testing.T) {
	publishedAt := time.Unix(100, 0).UTC()
	description := "Описание"
	source := contentcatalogapi.LessonDetail{
		Lesson: contentcatalogapi.Lesson{
			ID: 10, CourseID: 5, CourseTitle: "Курс", Position: 2,
			LessonVersionID: 15, VersionNumber: 3, Title: "Урок",
			Description: &description, PublishedAt: &publishedAt, QuestionCount: 1,
		},
		Questions: []contentcatalogapi.LessonQuestion{{
			ID: 20, LessonVersionID: 15, QuestionNumber: 1, Prompt: "Вопрос?",
			AnswerType: "single_choice",
			Options:    []contentcatalogapi.QuestionOption{{ID: 21, Key: "A", Text: "Да"}},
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
		got.Questions[0].AnswerType != "single_choice" ||
		len(got.Questions[0].Options) != 1 || got.Questions[0].Options[0].IsCorrect {
		t.Fatalf("learner-safe question DTO mapping changed: %+v", got.Questions)
	}
}

func TestContentCatalogHTTPAdapterPreservesStaffQuestionProjection(t *testing.T) {
	explanation := "Разъяснение"
	translation := "Синодальный"
	source := contentcatalogapi.StaffQuestion{
		ID: 8, LessonVersionID: 9, QuestionNumber: 2, Prompt: "Что?",
		ExpectedAnswer: "Ответ", ExpectedExplanation: &explanation, Note: &explanation,
		AnswerType:     "multiple_choice",
		Options:        []contentcatalogapi.QuestionOption{{ID: 11, Key: "A", Text: "Да", IsCorrect: true}},
		Criteria:       []contentcatalogapi.QuestionCriterion{{Key: "meaning", Description: "Смысл", Weight: 1, Required: true}},
		CommonMistakes: []contentcatalogapi.CommonMistake{{Text: "Ошибка", Explanation: "Пояснение"}},
		BiblePassages: []contentcatalogapi.BiblePassage{{
			ID: 12, BookName: "Иоанна", Chapter: 17, StartVerse: 17, EndVerse: 17,
			TranslationName: &translation, PassageText: &explanation, SourceNote: &explanation,
		}},
	}
	adapter := newContentCatalogHTTPAdapter(nil, &authoringUseCaseStub{questions: []contentcatalogapi.StaffQuestion{source}})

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

func TestContentCatalogHTTPAdapterMapsPublicAPIErrors(t *testing.T) {
	err := mapContentCatalogApplicationError(contentcatalogapi.ErrNotFound)
	if !errors.Is(err, legacy.ErrNotFound) {
		t.Fatalf("not-found error = %v, want legacy ErrNotFound", err)
	}
	err = mapContentCatalogApplicationError(contentcatalogapi.ErrInvalidInput)
	if !errors.Is(err, legacy.ErrInvalidInput) {
		t.Fatalf("invalid-input error = %v, want legacy ErrInvalidInput", err)
	}
	if err := mapContentCatalogApplicationError(nil); err != nil {
		t.Fatalf("nil error mapping = %v, want nil", err)
	}
}

func contentCatalogTestStringPointer(value string) *string {
	return &value
}
