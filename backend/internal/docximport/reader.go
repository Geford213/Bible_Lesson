package docximport

import (
	"errors"
	"io"
	"strings"
)

var (
	ErrInvalidDOCX = errors.New("invalid or unsupported DOCX document")
	ErrTooLarge    = errors.New("DOCX document exceeds safety limits")
)

type Document struct {
	Text string
}

// Parse extracts plain paragraph text from a bounded OOXML package. It never writes
// archive entries to disk, follows relationships, loads external resources, or executes content.
func Parse(input io.Reader) (Document, error) {
	zr, err := openDOCXArchive(input)
	if err != nil {
		return Document{}, err
	}
	parts, err := inspectDOCXArchive(zr)
	if err != nil {
		return Document{}, err
	}

	contentTypesXML, err := readZipPart(parts.contentTypes)
	if err != nil {
		return Document{}, err
	}
	if err := validateContentTypes(contentTypesXML); err != nil {
		return Document{}, err
	}

	rootDocumentRelationshipFound := false
	for _, relationshipPart := range parts.relationshipParts {
		part, readErr := readZipPart(relationshipPart)
		if readErr != nil {
			return Document{}, readErr
		}
		isRoot := relationshipPart.Name == "_rels/.rels"
		found, validateErr := validateRelationships(part, isRoot)
		if validateErr != nil {
			return Document{}, validateErr
		}
		if isRoot {
			rootDocumentRelationshipFound = found
		}
	}
	if !rootDocumentRelationshipFound {
		return Document{}, ErrInvalidDOCX
	}

	part, err := readZipPart(parts.document)
	if err != nil {
		return Document{}, err
	}
	text, err := extractText(part)
	if err != nil {
		return Document{}, err
	}
	if strings.TrimSpace(text) == "" {
		return Document{}, ErrInvalidDOCX
	}
	return Document{Text: text}, nil
}
