package contentcatalog

import (
	"context"
	"errors"
	"testing"
	"time"

	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

type learningContentStub struct {
	version      contentcatalogapi.LessonVersion
	questions    []contentcatalogapi.LearningQuestion
	versionErr   error
	questionsErr error
}

func (stub *learningContentStub) GetPublishedCourseByID(context.Context, int64) (contentcatalogapi.Course, error) {
	return contentcatalogapi.Course{}, nil
}

func (stub *learningContentStub) ListPublishedCourseLessons(context.Context, int64) ([]contentcatalogapi.CourseLesson, error) {
	return nil, nil
}

func (stub *learningContentStub) GetLessonVersionByID(context.Context, int64, int64) (contentcatalogapi.LessonVersion, error) {
	return stub.version, stub.versionErr
}

func (stub *learningContentStub) ListQuestionsForVersion(context.Context, int64) ([]contentcatalogapi.LearningQuestion, error) {
	return stub.questions, stub.questionsErr
}

func TestQuestionReaderMapsOnlyLearnerSafeImmutableContent(t *testing.T) {
	description := "Published description"
	passageText := "A passage"
	now := time.Now().UTC()
	stub := &learningContentStub{
		version: contentcatalogapi.LessonVersion{
			ID: 20, LessonID: 10, Status: "archived", Description: &description,
		},
		questions: []contentcatalogapi.LearningQuestion{{
			ID: 30, LessonVersionID: 20, QuestionNumber: 1, Prompt: "Question?",
			AnswerType: "single_choice", Note: learningQuestionTestString("Read the passage first"), CreatedAt: now, UpdatedAt: now,
			Options: []contentcatalogapi.QuestionOption{
				{ID: 40, Key: "a", Text: "A", IsCorrect: false},
				{ID: 41, Key: "b", Text: "B", IsCorrect: true},
			},
			BiblePassages: []contentcatalogapi.BiblePassage{{
				ID: 50, BookName: "Genesis", Chapter: 1, StartVerse: 1, EndVerse: 2,
				PassageText: &passageText,
			}},
		}},
	}
	reader := NewQuestionReader(stub)
	questions, err := reader.GetLearningQuestions(context.Background(), 10, 20)
	if err != nil {
		t.Fatalf("GetLearningQuestions: %v", err)
	}
	if len(questions) != 1 || questions[0].ID != 30 || questions[0].LessonVersionID != 20 ||
		questions[0].QuestionNumber != 1 || questions[0].Prompt != "Question?" {
		t.Fatalf("question mapping lost immutable content: %+v", questions)
	}
	if len(questions[0].Options) != 2 ||
		questions[0].Options[1].ID != 41 ||
		questions[0].Options[1].Text != "B" {
		t.Fatalf("learner-safe options were not mapped: %+v", questions[0].Options)
	}
	if questions[0].Note == nil || *questions[0].Note != "Read the passage first" {
		t.Fatalf("learner-safe note was not mapped: %+v", questions[0].Note)
	}
	if len(questions[0].BiblePassages) != 1 || questions[0].BiblePassages[0].BookName != "Genesis" {
		t.Fatalf("Bible passage mapping lost metadata: %+v", questions[0].BiblePassages)
	}
	descriptionCopy, err := reader.GetLessonVersionDescription(context.Background(), 10, 20)
	if err != nil || descriptionCopy == nil || *descriptionCopy != description {
		t.Fatalf("description copy = %v, err=%v", descriptionCopy, err)
	}
	*descriptionCopy = "mutated copy"
	if *stub.version.Description != "Published description" {
		t.Fatal("reader exposed mutable Content & Catalog description storage")
	}
}

func TestQuestionReaderRejectsVersionMismatchAndOutOfVersionQuestion(t *testing.T) {
	stub := &learningContentStub{
		version: contentcatalogapi.LessonVersion{ID: 21, LessonID: 10, Status: "published"},
	}
	reader := NewQuestionReader(stub)
	if _, err := reader.GetLearningQuestions(context.Background(), 10, 20); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("version mismatch error = %v, want ErrNotFound", err)
	}

	stub.version.ID = 20
	stub.questions = []contentcatalogapi.LearningQuestion{{ID: 30, LessonVersionID: 99}}
	if _, err := reader.GetLearningQuestions(context.Background(), 10, 20); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("out-of-version question error = %v, want ErrInvalidState", err)
	}
}

func learningQuestionTestString(value string) *string { return &value }
