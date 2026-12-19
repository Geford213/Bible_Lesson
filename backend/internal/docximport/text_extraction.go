package docximport

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	maxExtractedBytes       = 1 << 20
	wordprocessingNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
)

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
