package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

type learningContentPortStub struct {
	version   contentdomain.LessonVersion
	questions []contentdomain.LessonQuestion
	err       error
}

func (s *learningContentPortStub) GetPublishedCourseByID(context.Context, int64) (contentdomain.Course, error) {
	return contentdomain.Course{}, nil
}
func (s *learningContentPortStub) ListPublishedCourseLessons(context.Context, int64) ([]contentdomain.CourseLesson, error) {
	return nil, nil
}
func (s *learningContentPortStub) GetLessonVersionByID(context.Context, int64, int64) (contentdomain.LessonVersion, error) {
	return s.version, s.err
}
func (s *learningContentPortStub) ListQuestionsForVersion(context.Context, int64) ([]contentdomain.LessonQuestion, error) {
	return s.questions, s.err
}

func TestLearningContentAdapterMapsModuleDomainIntoLegacyLearningTypes(t *testing.T) {
	explanation := "Пояснение"
	translation := "Синодальный"
	reader := &learningContentPortStub{
		version: contentdomain.LessonVersion{ID: 8, LessonID: 3, Status: "archived"},
		questions: []contentdomain.LessonQuestion{{
			ID: 11, LessonVersionID: 8, QuestionNumber: 1, Prompt: "Вопрос?",
			ExpectedAnswer: "Ответ", AnswerType: "single_choice", ExpectedExplanation: &explanation,
			Options:        []contentdomain.QuestionOption{{ID: 12, Key: "A", Text: "Да", IsCorrect: true}},
			Criteria:       []contentdomain.QuestionCriterion{{Key: "meaning", Description: "Смысл", Weight: 1, Required: true}},
			CommonMistakes: []contentdomain.CommonMistake{{Text: "Ошибка", Explanation: "Почему неверно"}},
			BiblePassages: []contentdomain.BiblePassage{{
				ID: 13, BookName: "Бытие", Chapter: 1, StartVerse: 1, EndVerse: 2,
				TranslationName: &translation, PassageText: &explanation,
			}},
			CreatedAt: time.Unix(1, 0), UpdatedAt: time.Unix(2, 0),
		}},
	}
	adapter := newLearningContentAdapter(reader)

	version, err := adapter.GetLessonVersionByID(context.Background(), 3, 8)
	if err != nil {
		t.Fatalf("GetLessonVersionByID(): %v", err)
	}
	if version.ID != 8 || version.LessonID != 3 || version.Status != "archived" {
		t.Fatalf("version metadata was not adapted: %+v", version)
	}
	questions, err := adapter.ListQuestionsForVersion(context.Background(), 8)
	if err != nil {
		t.Fatalf("ListQuestionsForVersion(): %v", err)
	}
	if len(questions) != 1 || questions[0].ID != 11 ||
		questions[0].Options[0].IsCorrect != true ||
		questions[0].Criteria[0].Key != "meaning" ||
		questions[0].BiblePassages[0].TranslationName == nil ||
		*questions[0].BiblePassages[0].TranslationName != translation {
		t.Fatalf("question content was not adapted: %+v", questions)
	}
}

func TestLearningContentAdapterMapsNotFoundError(t *testing.T) {
	adapter := newLearningContentAdapter(&learningContentPortStub{err: contentdomain.ErrNotFound})
	_, err := adapter.GetLessonVersionByID(context.Background(), 3, 8)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error=%v, want legacy ErrNotFound", err)
	}
}
