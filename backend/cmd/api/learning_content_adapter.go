package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

// learningContentAdapter is the Composition Root compatibility bridge between
// Content & Catalog's public port and the existing Learning application service.
type learningContentAdapter struct {
	reader ports.LearningContentReader
}

func newLearningContentAdapter(reader ports.LearningContentReader) *learningContentAdapter {
	return &learningContentAdapter{reader: reader}
}

func (a *learningContentAdapter) GetLessonVersionByID(
	ctx context.Context,
	lessonID, versionID int64,
) (service.LearningContentVersion, error) {
	version, err := a.reader.GetLessonVersionByID(ctx, lessonID, versionID)
	if err != nil {
		return service.LearningContentVersion{}, mapLearningContentError(err)
	}
	return service.LearningContentVersion{
		ID: version.ID, LessonID: version.LessonID, Status: version.Status,
	}, nil
}

func (a *learningContentAdapter) ListQuestionsForVersion(
	ctx context.Context,
	versionID int64,
) ([]domain.LessonQuestion, error) {
	questions, err := a.reader.ListQuestionsForVersion(ctx, versionID)
	if err != nil {
		return nil, mapLearningContentError(err)
	}
	result := make([]domain.LessonQuestion, 0, len(questions))
	for _, question := range questions {
		result = append(result, legacyLessonQuestion(question))
	}
	return result, nil
}

func legacyLessonQuestion(source contentdomain.LessonQuestion) domain.LessonQuestion {
	result := domain.LessonQuestion{
		ID: source.ID, LessonVersionID: source.LessonVersionID,
		QuestionNumber: source.QuestionNumber, Prompt: source.Prompt,
		ExpectedAnswer: source.ExpectedAnswer, AnswerType: source.AnswerType,
		ExpectedExplanation: cloneContentString(source.ExpectedExplanation),
		Note:                cloneContentString(source.Note),
		CreatedAt:           source.CreatedAt, UpdatedAt: source.UpdatedAt,
		Options:        make([]domain.QuestionOption, 0, len(source.Options)),
		Criteria:       make([]domain.QuestionCriterion, 0, len(source.Criteria)),
		CommonMistakes: make([]domain.CommonMistake, 0, len(source.CommonMistakes)),
		BiblePassages:  make([]domain.BiblePassage, 0, len(source.BiblePassages)),
	}
	for _, option := range source.Options {
		result.Options = append(result.Options, domain.QuestionOption{
			ID: option.ID, Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, criterion := range source.Criteria {
		result.Criteria = append(result.Criteria, domain.QuestionCriterion{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: criterion.Required,
		})
	}
	for _, mistake := range source.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, domain.CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range source.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, domain.BiblePassage{
			ID: passage.ID, BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cloneContentString(passage.TranslationName),
			PassageText:     cloneContentString(passage.PassageText),
			SourceNote:      cloneContentString(passage.SourceNote),
		})
	}
	return result
}

func cloneContentString(value *string) *string {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func mapLearningContentError(err error) error {
	switch {
	case errors.Is(err, contentdomain.ErrNotFound):
		return fmt.Errorf("%w: %w", domain.ErrNotFound, err)
	case errors.Is(err, contentdomain.ErrConflict):
		return fmt.Errorf("%w: %w", domain.ErrConflict, err)
	case errors.Is(err, contentdomain.ErrInvalidContent):
		return fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
	case errors.Is(err, contentdomain.ErrInvalidState):
		return fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
	default:
		return err
	}
}

var _ service.LearningContentStore = (*learningContentAdapter)(nil)
