package docx

import (
	"fmt"
	"io"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/docximport"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
)

// Adapter translates the existing bounded DOCX/OOXML parser into the
// Content & Catalog document ports. It performs no persistence or side effects.
type Adapter struct{}

func NewAdapter() *Adapter {
	return &Adapter{}
}

func (a *Adapter) ExtractText(input io.Reader) (string, error) {
	document, err := docximport.Parse(input)
	if err != nil {
		return "", err
	}
	return document.Text, nil
}

func (a *Adapter) ParseLessonDocument(input io.Reader) (domain.ImportedLessonContent, error) {
	text, err := a.ExtractText(input)
	if err != nil {
		return domain.ImportedLessonContent{}, err
	}
	parsed, err := docximport.ParseLesson(text)
	if err != nil {
		return domain.ImportedLessonContent{}, fmt.Errorf("%w: %w", domain.ErrInvalidContent, err)
	}

	content := domain.ImportedLessonContent{
		Title: parsed.Title, Description: parsed.Description,
		Questions: make([]domain.ImportDraftQuestionParams, 0, len(parsed.Questions)),
	}
	for _, source := range parsed.Questions {
		question := domain.ImportDraftQuestionParams{
			Number: source.Number, Prompt: source.Prompt, AnswerType: source.AnswerType,
			ExpectedAnswer: source.ExpectedAnswer, ExpectedExplanation: source.ExpectedExplanation,
			Note:          source.Note,
			Options:       make([]domain.ImportDraftOptionInput, 0, len(source.Options)),
			BiblePassages: make([]domain.BiblePassageInput, 0, len(source.BiblePassages)),
		}
		for _, option := range source.Options {
			question.Options = append(question.Options, domain.ImportDraftOptionInput{
				Text: option.Text, IsCorrect: option.IsCorrect,
			})
		}
		for _, passage := range source.BiblePassages {
			question.BiblePassages = append(question.BiblePassages, domain.BiblePassageInput{
				BookName: passage.BookName, Chapter: passage.Chapter,
				StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
				PassageText: passage.PassageText,
			})
		}
		content.Questions = append(content.Questions, question)
	}
	if err := content.Validate(); err != nil {
		return domain.ImportedLessonContent{}, err
	}
	return content, nil
}

var (
	_ ports.LessonDocumentParser        = (*Adapter)(nil)
	_ ports.LessonDocumentTextExtractor = (*Adapter)(nil)
)
