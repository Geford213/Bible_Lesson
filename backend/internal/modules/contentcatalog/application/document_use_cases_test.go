package application

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
)

type lessonDocumentParserStub struct {
	content domain.ImportedLessonContent
	err     error
	called  bool
}

func (s *lessonDocumentParserStub) ParseLessonDocument(_ io.Reader) (domain.ImportedLessonContent, error) {
	s.called = true
	return s.content, s.err
}

type lessonDocumentTextExtractorStub struct {
	text   string
	err    error
	called bool
}

func (s *lessonDocumentTextExtractorStub) ExtractText(_ io.Reader) (string, error) {
	s.called = true
	return s.text, s.err
}

func documentAuthoringService(stub *authoringPortsStub, parser *lessonDocumentParserStub, extractor *lessonDocumentTextExtractorStub) *AuthoringService {
	var parserPort ports.LessonDocumentParser
	if parser != nil {
		parserPort = parser
	}
	var textExtractorPort ports.LessonDocumentTextExtractor
	if extractor != nil {
		textExtractorPort = extractor
	}
	return NewAuthoringService(AuthoringDependencies{
		Lessons: stub, DocumentParser: parserPort, DocumentTextExtractor: textExtractorPort,
	})
}

func TestAuthoringServiceImportsParsedDocumentAsAtomicDraftCommand(t *testing.T) {
	writer := &authoringPortsStub{}
	parser := &lessonDocumentParserStub{content: domain.ImportedLessonContent{
		Title: "Новый урок",
		Questions: []domain.ImportDraftQuestionParams{{
			Number: 1, Prompt: "Вопрос?", AnswerType: domain.AnswerTypeSingleChoice,
			Options: []domain.ImportDraftOptionInput{
				{Text: "Верно", IsCorrect: true},
				{Text: "Неверно"},
			},
		}},
	}}
	service := documentAuthoringService(writer, parser, nil)

	lesson, err := service.ImportLessonDocument(context.Background(), 7, strings.NewReader("docx bytes"), 11)
	if err != nil {
		t.Fatalf("ImportLessonDocument(): %v", err)
	}
	if !parser.called || writer.importCalls != 1 {
		t.Fatalf("document was not parsed and persisted once: parser=%v imports=%d", parser.called, writer.importCalls)
	}
	if writer.imported.CourseID != 7 || writer.imported.CreatedByStaffID != 11 ||
		writer.imported.Title != "Новый урок" || len(writer.imported.Questions) != 1 ||
		lesson.Title != "Новый урок" {
		t.Fatalf("unexpected imported draft command: lesson=%+v params=%+v", lesson, writer.imported)
	}
}

func TestAuthoringServiceRejectsInvalidDocumentBeforePersistence(t *testing.T) {
	writer := &authoringPortsStub{}
	parser := &lessonDocumentParserStub{content: domain.ImportedLessonContent{
		Title: "Урок",
		Questions: []domain.ImportDraftQuestionParams{{
			Number: 1, Prompt: "Выберите ответ", AnswerType: domain.AnswerTypeSingleChoice,
			Options: []domain.ImportDraftOptionInput{{Text: "A"}, {Text: "B"}},
		}},
	}}
	service := documentAuthoringService(writer, parser, nil)

	_, err := service.ImportLessonDocument(context.Background(), 7, strings.NewReader("docx bytes"), 11)
	if !errors.Is(err, domain.ErrInvalidContent) {
		t.Fatalf("error=%v, want ErrInvalidContent", err)
	}
	if writer.importCalls != 0 {
		t.Fatalf("invalid document reached persistence: imports=%d", writer.importCalls)
	}
}

func TestAuthoringServicePropagatesDocumentParserError(t *testing.T) {
	wantErr := errors.New("invalid docx archive")
	writer := &authoringPortsStub{}
	parser := &lessonDocumentParserStub{err: wantErr}
	service := documentAuthoringService(writer, parser, nil)

	_, err := service.ImportLessonDocument(context.Background(), 7, strings.NewReader("docx bytes"), 11)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error=%v, want %v", err, wantErr)
	}
	if writer.importCalls != 0 {
		t.Fatalf("failed parser reached persistence: imports=%d", writer.importCalls)
	}
}

func TestAuthoringServicePreviewsDocumentThroughTextExtractor(t *testing.T) {
	extractor := &lessonDocumentTextExtractorStub{text: "Название урока"}
	service := documentAuthoringService(&authoringPortsStub{}, nil, extractor)

	text, err := service.ExtractLessonDocumentText(strings.NewReader("docx bytes"))
	if err != nil {
		t.Fatalf("ExtractLessonDocumentText(): %v", err)
	}
	if !extractor.called || text != "Название урока" {
		t.Fatalf("unexpected preview result: called=%v text=%q", extractor.called, text)
	}
}

func TestAuthoringServiceRejectsDocumentOperationsWithoutAdapters(t *testing.T) {
	service := documentAuthoringService(&authoringPortsStub{}, nil, nil)
	if _, err := service.ExtractLessonDocumentText(strings.NewReader("docx")); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("preview error=%v, want ErrInvalidState", err)
	}
	if _, err := service.ImportLessonDocument(context.Background(), 7, strings.NewReader("docx"), 11); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("import error=%v, want ErrInvalidState", err)
	}
}
