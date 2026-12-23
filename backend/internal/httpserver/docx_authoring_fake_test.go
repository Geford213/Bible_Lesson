package httpserver

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/docximport"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

// The HTTP tests keep a lightweight document adapter fake that delegates to the
// same low-level parser. Production routes use Content & Catalog application use cases.
func (f *fakeStaffAuthoringAPI) ExtractLessonDocumentText(input io.Reader) (string, error) {
	document, err := docximport.Parse(input)
	if err != nil {
		return "", mapFakeDOCXError(err, false)
	}
	return document.Text, nil
}

func (f *fakeStaffAuthoringAPI) ImportLessonDocument(
	ctx context.Context,
	courseID int64,
	input io.Reader,
	createdByStaffID int64,
) (domain.Lesson, error) {
	document, err := docximport.Parse(input)
	if err != nil {
		return domain.Lesson{}, mapFakeDOCXError(err, true)
	}
	parsed, err := docximport.ParseLesson(document.Text)
	if err != nil {
		return domain.Lesson{}, fmt.Errorf("%w: %w", ErrInvalidLessonDocument, err)
	}

	params := domain.ImportDraftLessonParams{
		CourseID: courseID, Title: parsed.Title, Description: parsed.Description,
		CreatedByStaffID: createdByStaffID,
		Questions:        make([]domain.ImportDraftQuestionParams, 0, len(parsed.Questions)),
	}
	for _, imported := range parsed.Questions {
		question := domain.ImportDraftQuestionParams{
			Number: imported.Number, Prompt: imported.Prompt, AnswerType: imported.AnswerType,
			ExpectedAnswer: imported.ExpectedAnswer, ExpectedExplanation: imported.ExpectedExplanation,
			Note:          imported.Note,
			Options:       make([]domain.ImportDraftOptionInput, 0, len(imported.Options)),
			BiblePassages: make([]domain.BiblePassageInput, 0, len(imported.BiblePassages)),
		}
		for _, option := range imported.Options {
			question.Options = append(question.Options, domain.ImportDraftOptionInput{
				Text: option.Text, IsCorrect: option.IsCorrect,
			})
		}
		for _, passage := range imported.BiblePassages {
			question.BiblePassages = append(question.BiblePassages, domain.BiblePassageInput{
				BookName: passage.BookName, Chapter: passage.Chapter,
				StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
				PassageText: passage.PassageText,
			})
		}
		params.Questions = append(params.Questions, question)
	}
	return f.ImportDraftLesson(ctx, params)
}

func mapFakeDOCXError(err error, importing bool) error {
	switch {
	case errors.Is(err, docximport.ErrTooLarge):
		return fmt.Errorf("%w: %w", ErrDOCXUploadTooLarge, err)
	case errors.Is(err, docximport.ErrInvalidDOCX):
		return fmt.Errorf("%w: %w", ErrInvalidDOCX, err)
	case importing:
		return fmt.Errorf("%w: %w", ErrInvalidLessonDocument, err)
	default:
		return err
	}
}
