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

type learningContentAPIStub struct {
	version           contentcatalogapi.LessonVersion
	questions         []contentcatalogapi.LearningQuestion
	err               error
	requestedLessonID int64
	requestedVersion  int64
	questionsVersion  int64
}

func (s *learningContentAPIStub) GetPublishedCourseByID(context.Context, int64) (contentcatalogapi.Course, error) {
	return contentcatalogapi.Course{}, nil
}

func (s *learningContentAPIStub) ListPublishedCourseLessons(context.Context, int64) ([]contentcatalogapi.CourseLesson, error) {
	return nil, nil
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
			Note: &note,
			Options: []contentcatalogapi.QuestionOption{{ID: 12, Key: "A", Text: "Да", IsCorrect: true}},
			Criteria: []contentcatalogapi.QuestionCriterion{{Key: "meaning", Description: "Смысл", Weight: 1, Required: true}},
			CommonMistakes: []contentcatalogapi.CommonMistake{{Text: "Ошибка", Explanation: "Почему неверно"}},
			BiblePassages: []contentcatalogapi.BiblePassage{{
				ID: 13, BookName: "Бытие", Chapter: 1, StartVerse: 1, EndVerse: 2,
				TranslationName: &translation, PassageText: &passageText, SourceNote: &sourceNote,
			}},
			CreatedAt: createdAt, UpdatedAt: updatedAt,
		}},
	}
	adapter := newLearningContentAdapter(reader)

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
			adapter := newLearningContentAdapter(&learningContentAPIStub{err: test.api})
			_, err := adapter.GetLessonVersionByID(context.Background(), 3, 8)
			if !errors.Is(err, test.want) {
				t.Fatalf("error=%v, want errors.Is(_, %v)", err, test.want)
			}
			if !errors.Is(err, test.api) {
				t.Fatalf("API error identity was lost: %v", err)
			}
		})
	}
}

func TestLearningContentAdapterRejectsNilReader(t *testing.T) {
	var adapter *learningContentAdapter
	if _, err := adapter.GetLessonVersionByID(context.Background(), 3, 8); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("nil adapter error=%v, want ErrInvalidState", err)
	}
	adapter = newLearningContentAdapter(nil)
	if _, err := adapter.ListQuestionsForVersion(context.Background(), 8); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("nil reader error=%v, want ErrInvalidState", err)
	}
}

var _ service.LearningContentStore = (*learningContentAdapter)(nil)
