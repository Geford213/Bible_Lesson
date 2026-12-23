package ports

import (
	"io"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

// LessonDocumentParser converts an uploaded lesson document into validated
// in-memory content. It must not persist, publish, or enqueue external work.
// Implementations preserve the bounded DOCX/OOXML safety policy and lesson format.
type LessonDocumentParser interface {
	ParseLessonDocument(io.Reader) (domain.ImportedLessonContent, error)
}

// LessonDocumentTextExtractor extracts preview text from a supported lesson
// document without creating or publishing content.
type LessonDocumentTextExtractor interface {
	ExtractText(io.Reader) (string, error)
}
