package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type learningContentLegacyQuestionStoreStub struct {
	calls int
}

func (s *learningContentLegacyQuestionStoreStub) ListQuestionsForVersion(context.Context, int64) ([]domain.LessonQuestion, error) {
	s.calls++
	return nil, nil
}

type learningContentReaderStub struct {
	version            LearningContentVersion
	versionErr         error
	questions          []domain.LessonQuestion
	questionsErr       error
	requestedLessonID  int64
	requestedVersionID int64
	questionsVersionID int64
}

func (s *learningContentReaderStub) GetLessonVersionByID(_ context.Context, lessonID, versionID int64) (LearningContentVersion, error) {
	s.requestedLessonID, s.requestedVersionID = lessonID, versionID
	return s.version, s.versionErr
}
func (s *learningContentReaderStub) ListQuestionsForVersion(_ context.Context, versionID int64) ([]domain.LessonQuestion, error) {
	s.questionsVersionID = versionID
	return s.questions, s.questionsErr
}

func TestLearningReadsExactArchivedVersionFromContentCatalog(t *testing.T) {
	reader := &learningContentReaderStub{
		version: LearningContentVersion{
			ID: 92, LessonID: 17, Status: "archived",
		},
		questions: []domain.LessonQuestion{{
			ID: 301, LessonVersionID: 92, QuestionNumber: 1, Prompt: "Вопрос?",
			Options:             []domain.QuestionOption{{ID: 401, Key: "A", Text: "Ответ", IsCorrect: true}},
			ExpectedExplanation: contentReaderTestStringPointer("Пояснение"),
			CreatedAt:           time.Unix(1, 0), UpdatedAt: time.Unix(2, 0),
		}},
	}
	legacyQuestionStore := &learningContentLegacyQuestionStoreStub{}
	learning := NewLearningServiceWithContentReader(
		nil, nil, legacyQuestionStore, nil, nil, nil, reader,
	)

	questions, err := learning.listQuestionsForVersion(context.Background(), 17, 92)
	if err != nil {
		t.Fatalf("listQuestionsForVersion(): %v", err)
	}
	if reader.requestedLessonID != 17 || reader.requestedVersionID != 92 || reader.questionsVersionID != 92 {
		t.Fatalf("content lookup did not use frozen version IDs: lesson=%d version=%d questionsVersion=%d",
			reader.requestedLessonID, reader.requestedVersionID, reader.questionsVersionID)
	}
	if legacyQuestionStore.calls != 0 {
		t.Fatalf("legacy question repository bypassed Content & Catalog: calls=%d", legacyQuestionStore.calls)
	}
	if len(questions) != 1 || questions[0].ID != 301 ||
		questions[0].Options[0].ID != 401 || !questions[0].Options[0].IsCorrect ||
		questions[0].ExpectedExplanation == nil || *questions[0].ExpectedExplanation != "Пояснение" {
		t.Fatalf("content was not adapted to Learning's compatibility model: %+v", questions)
	}
}

func TestLearningRejectsContentReaderReturningDifferentVersion(t *testing.T) {
	reader := &learningContentReaderStub{
		version: LearningContentVersion{
			ID: 93, LessonID: 17, Status: "published",
		},
	}
	learning := NewLearningServiceWithContentReader(nil, nil, nil, nil, nil, nil, reader)
	_, err := learning.listQuestionsForVersion(context.Background(), 17, 92)
	if !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("error=%v, want ErrInvalidState", err)
	}
	if reader.questionsVersionID != 0 {
		t.Fatalf("questions loaded after version mismatch: %d", reader.questionsVersionID)
	}
}

func TestLearningMapsContentCatalogNotFoundToLegacyError(t *testing.T) {
	reader := &learningContentReaderStub{versionErr: domain.ErrNotFound}
	learning := NewLearningServiceWithContentReader(nil, nil, nil, nil, nil, nil, reader)
	_, err := learning.listQuestionsForVersion(context.Background(), 17, 92)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error=%v, want legacy ErrNotFound", err)
	}
}

func contentReaderTestStringPointer(value string) *string {
	return &value
}
