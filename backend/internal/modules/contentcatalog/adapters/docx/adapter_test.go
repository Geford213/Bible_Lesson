package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/docximport"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

const testContentTypes = `<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
</Types>`

const testRootRelationships = `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`

func makeDOCX(t *testing.T, text string) []byte {
	t.Helper()
	var document strings.Builder
	document.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, line := range strings.Split(text, "\n") {
		document.WriteString("<w:p><w:r><w:t>")
		document.WriteString(line)
		document.WriteString("</w:t></w:r></w:p>")
	}
	document.WriteString("</w:body></w:document>")

	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, content := range map[string]string{
		"[Content_Types].xml": testContentTypes,
		"_rels/.rels":         testRootRelationships,
		"word/":               "",
		"word/document.xml":   document.String(),
	} {
		part, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAdapterExtractsTextAndMapsLessonContent(t *testing.T) {
	input := makeDOCX(t, strings.Join([]string{
		"Название урока: Завет",
		"Введение: Краткий вводный текст",
		"Вопрос 1: Что говорится в тексте?",
		"Предполагаемый ответ: Бог заключил завет.",
		"Объяснение: Ответ раскрывает основную мысль.",
		"Пометка: Проверьте контекст.",
		"Библейские ссылки: Бытие 1:1-2",
		"Текст Писания: В начале сотворил Бог небо и землю.",
	}, "\n"))
	adapter := NewAdapter()

	text, err := adapter.ExtractText(bytes.NewReader(input))
	if err != nil {
		t.Fatalf("ExtractText(): %v", err)
	}
	if !strings.Contains(text, "Название урока: Завет") || !strings.Contains(text, "Вопрос 1:") {
		t.Fatalf("extracted text is incomplete: %q", text)
	}

	content, err := adapter.ParseLessonDocument(bytes.NewReader(input))
	if err != nil {
		t.Fatalf("ParseLessonDocument(): %v", err)
	}
	if content.Title != "Завет" || content.Description == nil || *content.Description != "Краткий вводный текст" ||
		len(content.Questions) != 1 {
		t.Fatalf("unexpected lesson content: %+v", content)
	}
	question := content.Questions[0]
	if question.AnswerType != domain.AnswerTypeText ||
		question.ExpectedAnswer != "Бог заключил завет." ||
		question.ExpectedExplanation == nil || *question.ExpectedExplanation != "Ответ раскрывает основную мысль." ||
		question.Note == nil || *question.Note != "Проверьте контекст." ||
		len(question.BiblePassages) != 1 {
		t.Fatalf("question fields were not mapped: %+v", question)
	}
	passage := question.BiblePassages[0]
	if passage.BookName != "Бытие" || passage.Chapter != 1 || passage.StartVerse != 1 ||
		passage.EndVerse != 2 || passage.PassageText == nil {
		t.Fatalf("Bible passage was not mapped: %+v", passage)
	}
}

func TestAdapterClassifiesMalformedLessonAsInvalidContent(t *testing.T) {
	adapter := NewAdapter()
	_, err := adapter.ParseLessonDocument(bytes.NewReader(makeDOCX(t, "Это не структурированный урок")))
	if !errors.Is(err, domain.ErrInvalidContent) {
		t.Fatalf("ParseLessonDocument() error = %v, want domain.ErrInvalidContent", err)
	}
}

func TestAdapterPreservesDOCXSafetyErrors(t *testing.T) {
	adapter := NewAdapter()
	_, err := adapter.ExtractText(bytes.NewReader([]byte("not a DOCX")))
	if !errors.Is(err, docximport.ErrInvalidDOCX) {
		t.Fatalf("ExtractText() error = %v, want ErrInvalidDOCX", err)
	}
	_, err = adapter.ParseLessonDocument(bytes.NewReader([]byte("not a DOCX")))
	if !errors.Is(err, docximport.ErrInvalidDOCX) {
		t.Fatalf("ParseLessonDocument() error = %v, want ErrInvalidDOCX", err)
	}
}
