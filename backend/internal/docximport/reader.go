package docximport

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	maxArchiveBytes   = 8 << 20
	maxEntries        = 256
	maxEntryBytes     = 4 << 20
	maxTotalBytes     = 16 << 20
	maxExtractedBytes = 1 << 20
	maxXMLTokens      = 250_000
	maxXMLDepth       = 128
	documentPart      = "word/document.xml"

	wordprocessingNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	contentTypesNamespace   = "http://schemas.openxmlformats.org/package/2006/content-types"
	relationshipsNamespace  = "http://schemas.openxmlformats.org/package/2006/relationships"
	officeDocumentRelType   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
	documentContentType     = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"
	templateContentType     = "application/vnd.openxmlformats-officedocument.wordprocessingml.template.main+xml"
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
	if input == nil {
		return Document{}, ErrInvalidDOCX
	}
	raw, err := io.ReadAll(io.LimitReader(input, maxArchiveBytes+1))
	if err != nil {
		return Document{}, fmt.Errorf("%w: read archive", ErrInvalidDOCX)
	}
	if len(raw) > maxArchiveBytes {
		return Document{}, ErrTooLarge
	}
	if len(raw) < 4 || !bytes.Equal(raw[:2], []byte{'P', 'K'}) {
		return Document{}, ErrInvalidDOCX
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return Document{}, fmt.Errorf("%w: malformed ZIP", ErrInvalidDOCX)
	}
	if len(zr.File) == 0 {
		return Document{}, ErrInvalidDOCX
	}
	if len(zr.File) > maxEntries {
		return Document{}, ErrTooLarge
	}

	var doc, contentTypes, rootRelationships *zip.File
	var relationshipParts []*zip.File
	var total uint64
	seenNames := make(map[string]struct{}, len(zr.File))
	for _, f := range zr.File {
		name := f.Name
		validationName := strings.TrimSuffix(name, "/")
		clean := path.Clean(validationName)
		if name == "" || !utf8.ValidString(name) || strings.Contains(name, "\\") || strings.Contains(name, ":") ||
			path.IsAbs(validationName) || validationName == "" || clean == ".." ||
			strings.HasPrefix(clean, "../") || clean != validationName {
			return Document{}, ErrInvalidDOCX
		}
		lower := strings.ToLower(validationName)
		if _, exists := seenNames[lower]; exists {
			// Case-folded duplicates are ambiguous across ZIP/OOXML consumers.
			return Document{}, ErrInvalidDOCX
		}
		seenNames[lower] = struct{}{}

		mode := f.Mode()
		if f.Flags&1 != 0 || (mode.Type() != 0 && !mode.IsRegular() && !mode.IsDir()) {
			return Document{}, ErrInvalidDOCX
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return Document{}, ErrInvalidDOCX
		}
		if strings.Contains(lower, "vbaproject") || strings.Contains(lower, "oleobject") ||
			strings.Contains(lower, "activex") || strings.HasPrefix(lower, "word/embeddings/") ||
			strings.HasPrefix(lower, "customui/") {
			return Document{}, ErrInvalidDOCX
		}
		if f.UncompressedSize64 > maxEntryBytes {
			return Document{}, ErrTooLarge
		}
		total += f.UncompressedSize64
		if total > maxTotalBytes {
			return Document{}, ErrTooLarge
		}

		switch name {
		case documentPart:
			doc = f
		case "[Content_Types].xml":
			contentTypes = f
		case "_rels/.rels":
			rootRelationships = f
		}
		if strings.HasSuffix(lower, ".rels") {
			relationshipParts = append(relationshipParts, f)
		}
	}
	if doc == nil || contentTypes == nil || rootRelationships == nil {
		return Document{}, ErrInvalidDOCX
	}

	contentTypesXML, err := readZipPart(contentTypes)
	if err != nil {
		return Document{}, err
	}
	if err := validateContentTypes(contentTypesXML); err != nil {
		return Document{}, err
	}

	rootDocumentRelationshipFound := false
	for _, relationshipPart := range relationshipParts {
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

	part, err := readZipPart(doc)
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

func readZipPart(file *zip.File) ([]byte, error) {
	if file == nil {
		return nil, ErrInvalidDOCX
	}
	if file.UncompressedSize64 > maxEntryBytes {
		return nil, ErrTooLarge
	}
	rc, err := file.Open()
	if err != nil {
		return nil, ErrInvalidDOCX
	}
	part, readErr := io.ReadAll(io.LimitReader(rc, maxEntryBytes+1))
	closeErr := rc.Close()
	if readErr != nil || closeErr != nil {
		return nil, ErrInvalidDOCX
	}
	if len(part) > maxEntryBytes {
		return nil, ErrTooLarge
	}
	if uint64(len(part)) != file.UncompressedSize64 {
		return nil, ErrInvalidDOCX
	}
	return part, nil
}

func validateContentTypes(content []byte) error {
	d := xml.NewDecoder(bytes.NewReader(content))
	d.Strict = true
	depth, tokens := 0, 0
	rootSeen, rootClosed, documentTypeSeen := false, false, false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: malformed content types XML", ErrInvalidDOCX)
		}
		tokens++
		if tokens > maxXMLTokens {
			return ErrTooLarge
		}
		switch value := tok.(type) {
		case xml.Directive:
			return ErrInvalidDOCX
		case xml.ProcInst:
			if !strings.EqualFold(value.Target, "xml") {
				return ErrInvalidDOCX
			}
		case xml.StartElement:
			depth++
			if depth > maxXMLDepth {
				return ErrTooLarge
			}
			if !rootSeen {
				if depth != 1 || value.Name.Space != contentTypesNamespace || value.Name.Local != "Types" {
					return ErrInvalidDOCX
				}
				rootSeen = true
				continue
			}
			if depth == 2 && (value.Name.Space != contentTypesNamespace ||
				(value.Name.Local != "Override" && value.Name.Local != "Default")) {
				return ErrInvalidDOCX
			}
			if depth > 2 {
				return ErrInvalidDOCX
			}
			if depth == 2 && value.Name.Space == contentTypesNamespace && value.Name.Local == "Override" {
				var partName, contentType string
				for _, attr := range value.Attr {
					if attr.Name.Space != "" {
						continue
					}
					switch attr.Name.Local {
					case "PartName":
						partName = attr.Value
					case "ContentType":
						contentType = attr.Value
					}
				}
				if partName == "/"+documentPart {
					if documentTypeSeen || (contentType != documentContentType && contentType != templateContentType) {
						return ErrInvalidDOCX
					}
					documentTypeSeen = true
				}
				if strings.Contains(strings.ToLower(contentType), "macroenabled") ||
					strings.Contains(strings.ToLower(contentType), "vbaproject") {
					return ErrInvalidDOCX
				}
			}
		case xml.EndElement:
			if depth == 1 && value.Name.Space == contentTypesNamespace && value.Name.Local == "Types" {
				rootClosed = true
			}
			depth--
		}
	}
	if !rootSeen || !rootClosed || depth != 0 || !documentTypeSeen {
		return ErrInvalidDOCX
	}
	return nil
}

func validateRelationships(content []byte, requireOfficeDocument bool) (bool, error) {
	d := xml.NewDecoder(bytes.NewReader(content))
	d.Strict = true
	depth, tokens := 0, 0
	rootSeen, rootClosed := false, false
	officeDocumentCount := 0
	officeDocumentFound := false
	seenIDs := make(map[string]struct{})
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false, fmt.Errorf("%w: malformed relationships XML", ErrInvalidDOCX)
		}
		tokens++
		if tokens > maxXMLTokens {
			return false, ErrTooLarge
		}
		switch value := tok.(type) {
		case xml.Directive:
			return false, ErrInvalidDOCX
		case xml.ProcInst:
			if !strings.EqualFold(value.Target, "xml") {
				return false, ErrInvalidDOCX
			}
		case xml.StartElement:
			depth++
			if depth > maxXMLDepth {
				return false, ErrTooLarge
			}
			if !rootSeen {
				if depth != 1 || value.Name.Space != relationshipsNamespace || value.Name.Local != "Relationships" {
					return false, ErrInvalidDOCX
				}
				rootSeen = true
				continue
			}
			if depth != 2 || value.Name.Space != relationshipsNamespace || value.Name.Local != "Relationship" {
				return false, ErrInvalidDOCX
			}
			var id, relType, target, targetMode string
			for _, attr := range value.Attr {
				if attr.Name.Space != "" {
					continue
				}
				switch attr.Name.Local {
				case "Id":
					id = attr.Value
				case "Type":
					relType = attr.Value
				case "Target":
					target = attr.Value
				case "TargetMode":
					targetMode = attr.Value
				}
			}
			if id == "" || relType == "" || target == "" {
				return false, ErrInvalidDOCX
			}
			if _, exists := seenIDs[id]; exists {
				return false, ErrInvalidDOCX
			}
			seenIDs[id] = struct{}{}
			targetMode = strings.ToLower(strings.TrimSpace(targetMode))
			targetURL, parseErr := url.Parse(target)
			if parseErr != nil {
				return false, ErrInvalidDOCX
			}
			externalHyperlink := targetMode == "external" && strings.HasSuffix(relType, "/hyperlink")
			if targetMode != "" && targetMode != "external" {
				return false, ErrInvalidDOCX
			}
			if targetMode == "external" && !externalHyperlink {
				return false, ErrInvalidDOCX
			}
			if !externalHyperlink && (targetURL.IsAbs() || targetURL.Host != "") {
				return false, ErrInvalidDOCX
			}
			lowerType := strings.ToLower(relType)
			if strings.Contains(lowerType, "oleobject") || strings.Contains(lowerType, "activex") ||
				strings.Contains(lowerType, "vbaproject") || strings.HasSuffix(lowerType, "/package") {
				return false, ErrInvalidDOCX
			}
			if requireOfficeDocument && relType == officeDocumentRelType {
				officeDocumentCount++
				if targetURL.RawQuery != "" || targetURL.Fragment != "" || strings.Contains(targetURL.Path, "\\") {
					return false, ErrInvalidDOCX
				}
				partPath := strings.TrimPrefix(targetURL.Path, "/")
				if path.Clean(partPath) != documentPart {
					return false, ErrInvalidDOCX
				}
				officeDocumentFound = true
			}
		case xml.EndElement:
			if depth == 1 && value.Name.Space == relationshipsNamespace && value.Name.Local == "Relationships" {
				rootClosed = true
			}
			depth--
		}
	}
	if !rootSeen || !rootClosed || depth != 0 {
		return false, ErrInvalidDOCX
	}
	if requireOfficeDocument && (officeDocumentCount != 1 || !officeDocumentFound) {
		return false, ErrInvalidDOCX
	}
	return officeDocumentFound, nil
}

func extractText(content []byte) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(content))
	d.Strict = true
	var out strings.Builder
	depth, tokens := 0, 0
	rootSeen, rootClosed, bodySeen := false, false, false
	bodyDepth, paragraphDepth, textDepth := 0, 0, 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w: malformed document XML", ErrInvalidDOCX)
		}
		tokens++
		if tokens > maxXMLTokens {
			return "", ErrTooLarge
		}
		switch value := tok.(type) {
		case xml.Directive:
			return "", ErrInvalidDOCX
		case xml.ProcInst:
			if !strings.EqualFold(value.Target, "xml") {
				return "", ErrInvalidDOCX
			}
		case xml.StartElement:
			depth++
			if depth > maxXMLDepth {
				return "", ErrTooLarge
			}
			if !rootSeen {
				if depth != 1 || value.Name.Space != wordprocessingNamespace || value.Name.Local != "document" {
					return "", ErrInvalidDOCX
				}
				rootSeen = true
				continue
			}
			if value.Name.Space != wordprocessingNamespace {
				continue
			}
			switch value.Name.Local {
			case "body":
				if depth != 2 || bodySeen || bodyDepth != 0 {
					return "", ErrInvalidDOCX
				}
				bodySeen = true
				bodyDepth = depth
			case "p":
				if bodyDepth > 0 {
					if paragraphDepth != 0 {
						return "", ErrInvalidDOCX
					}
					paragraphDepth = depth
				}
			case "t":
				if paragraphDepth > 0 {
					if textDepth != 0 {
						return "", ErrInvalidDOCX
					}
					textDepth = depth
				}
			case "tab":
				if paragraphDepth > 0 {
					out.WriteByte('\t')
				}
			case "br", "cr":
				if paragraphDepth > 0 {
					out.WriteByte('\n')
				}
			}
		case xml.CharData:
			if textDepth > 0 {
				out.Write([]byte(value))
			}
		case xml.EndElement:
			if value.Name.Space == wordprocessingNamespace {
				switch value.Name.Local {
				case "t":
					if textDepth == depth {
						textDepth = 0
					}
				case "p":
					if paragraphDepth == depth {
						out.WriteByte('\n')
						paragraphDepth = 0
					}
				case "body":
					if bodyDepth == depth {
						bodyDepth = 0
					}
				case "document":
					if depth == 1 {
						rootClosed = true
					}
				}
			}
			depth--
		}
		if out.Len() > maxExtractedBytes {
			return "", ErrTooLarge
		}
	}
	if !rootSeen || !rootClosed || !bodySeen || bodyDepth != 0 || depth != 0 {
		return "", ErrInvalidDOCX
	}
	text := strings.TrimSpace(out.String())
	if !utf8.ValidString(text) {
		return "", ErrInvalidDOCX
	}
	return text, nil
}
