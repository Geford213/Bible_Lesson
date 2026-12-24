package contentcatalog

import (
	"context"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

// QuestionReader translates Content & Catalog's trusted immutable content
// contract into Learning-owned validation data. No catalog tables are queried here.
type QuestionReader struct {
	content api.LearningContent
}

func NewQuestionReader(content api.LearningContent) *QuestionReader {
	return &QuestionReader{content: content}
}

var _ ports.LearningQuestionReader = (*QuestionReader)(nil)

func (reader *QuestionReader) GetLearningQuestions(
	ctx context.Context,
	lessonID, lessonVersionID int64,
) ([]domain.LearningQuestion, error) {
	if reader == nil || reader.content == nil || lessonID <= 0 || lessonVersionID <= 0 {
		return nil, domain.ErrInvalidIdentifier
	}
	version, err := reader.content.GetLessonVersionByID(ctx, lessonID, lessonVersionID)
	if err != nil {
		return nil, err
	}
	if version.ID != lessonVersionID || version.LessonID != lessonID ||
		(version.Status != "published" && version.Status != "archived") {
		return nil, domain.ErrNotFound
	}
	questions, err := reader.content.ListQuestionsForVersion(ctx, lessonVersionID)
	if err != nil {
		return nil, err
	}
	result := make([]domain.LearningQuestion, 0, len(questions))
	for _, question := range questions {
		if question.LessonVersionID != lessonVersionID || question.ID <= 0 {
			return nil, fmt.Errorf("%w: Content & Catalog returned a question outside the requested lesson version", domain.ErrInvalidState)
		}
		item := domain.LearningQuestion{
			ID: question.ID, LessonVersionID: question.LessonVersionID,
			QuestionNumber: question.QuestionNumber, Prompt: question.Prompt,
			AnswerType: question.AnswerType,
			Note:       question.Note,
			CreatedAt:  question.CreatedAt, UpdatedAt: question.UpdatedAt,
			Options:       make([]domain.LearningQuestionOption, 0, len(question.Options)),
			BiblePassages: make([]domain.LearningBiblePassage, 0),
		}
		for _, option := range question.Options {
			item.Options = append(item.Options, domain.LearningQuestionOption{
				ID: option.ID, Key: option.Key, Text: option.Text,
			})
		}
		for _, passage := range question.BiblePassages {
			item.BiblePassages = append(item.BiblePassages, domain.LearningBiblePassage{
				ID: passage.ID, BookName: passage.BookName, Chapter: passage.Chapter,
				StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
				TranslationName: passage.TranslationName, PassageText: passage.PassageText,
				SourceNote: passage.SourceNote,
			})
		}
		result = append(result, item)
	}
	return result, nil
}

func (reader *QuestionReader) GetLessonVersionDescription(
	ctx context.Context,
	lessonID, lessonVersionID int64,
) (*string, error) {
	if reader == nil || reader.content == nil || lessonID <= 0 || lessonVersionID <= 0 {
		return nil, domain.ErrInvalidIdentifier
	}
	version, err := reader.content.GetLessonVersionByID(ctx, lessonID, lessonVersionID)
	if err != nil {
		return nil, err
	}
	if version.ID != lessonVersionID || version.LessonID != lessonID ||
		(version.Status != "published" && version.Status != "archived") {
		return nil, domain.ErrNotFound
	}
	if version.Description == nil {
		return nil, nil
	}
	description := *version.Description
	return &description, nil
}
