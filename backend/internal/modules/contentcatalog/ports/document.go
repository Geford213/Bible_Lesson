package ports

import (
	"io"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

// LessonDocumentParser converts an uploaded lesson document into validated
// in-memory content. It must not persist, publish, or enqueue external work.
// Implementations are responsible for the current bounded DOCX/OOXML safety
// policy and the existing lesson document format.
type LessonDocumentParser interface {
	ParseLessonDocument(io.Reader) (domain.ImportedLessonContent, error)
}
