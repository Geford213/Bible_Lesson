package docximport

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
)

const (
	maxXMLTokens = 250_000
	maxXMLDepth  = 128

	documentPart           = "word/document.xml"
	contentTypesNamespace  = "http://schemas.openxmlformats.org/package/2006/content-types"
	relationshipsNamespace = "http://schemas.openxmlformats.org/package/2006/relationships"
	officeDocumentRelType  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
	documentContentType    = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"
	templateContentType    = "application/vnd.openxmlformats-officedocument.wordprocessingml.template.main+xml"
)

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
