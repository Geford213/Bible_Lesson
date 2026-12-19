package docximport

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	maxArchiveBytes = 8 << 20
	maxEntries      = 256
	maxEntryBytes   = 4 << 20
	maxTotalBytes   = 16 << 20
)

type docxArchiveParts struct {
	document          *zip.File
	contentTypes      *zip.File
	rootRelationships *zip.File
	relationshipParts []*zip.File
}

func openDOCXArchive(input io.Reader) (*zip.Reader, error) {
	if input == nil {
		return nil, ErrInvalidDOCX
	}
	raw, err := io.ReadAll(io.LimitReader(input, maxArchiveBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read archive", ErrInvalidDOCX)
	}
	if len(raw) > maxArchiveBytes {
		return nil, ErrTooLarge
	}
	if len(raw) < 4 || !bytes.Equal(raw[:2], []byte{'P', 'K'}) {
		return nil, ErrInvalidDOCX
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("%w: malformed ZIP", ErrInvalidDOCX)
	}
	if len(zr.File) == 0 {
		return nil, ErrInvalidDOCX
	}
	if len(zr.File) > maxEntries {
		return nil, ErrTooLarge
	}
	return zr, nil
}

func inspectDOCXArchive(zr *zip.Reader) (docxArchiveParts, error) {
	var parts docxArchiveParts
	var total uint64
	seenNames := make(map[string]struct{}, len(zr.File))
	var total uint64
	seenNames := make(map[string]struct{}, len(zr.File))
	for _, f := range zr.File {
		name := f.Name
		validationName := strings.TrimSuffix(name, "/")
		clean := path.Clean(validationName)
		if name == "" || !utf8.ValidString(name) || strings.Contains(name, "\\") || strings.Contains(name, ":") ||
			path.IsAbs(validationName) || validationName == "" || clean == ".." ||
			strings.HasPrefix(clean, "../") || clean != validationName {
			return docxArchiveParts{}, ErrInvalidDOCX
		}
		lower := strings.ToLower(validationName)
		if _, exists := seenNames[lower]; exists {
			// Case-folded duplicates are ambiguous across ZIP/OOXML consumers.
			return docxArchiveParts{}, ErrInvalidDOCX
		}
		seenNames[lower] = struct{}{}

		mode := f.Mode()
		if f.Flags&1 != 0 || (mode.Type() != 0 && !mode.IsRegular() && !mode.IsDir()) {
			return docxArchiveParts{}, ErrInvalidDOCX
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return docxArchiveParts{}, ErrInvalidDOCX
		}
		if strings.Contains(lower, "vbaproject") || strings.Contains(lower, "oleobject") ||
			strings.Contains(lower, "activex") || strings.HasPrefix(lower, "word/embeddings/") ||
			strings.HasPrefix(lower, "customui/") {
			return docxArchiveParts{}, ErrInvalidDOCX
		}
		if f.UncompressedSize64 > maxEntryBytes {
			return docxArchiveParts{}, ErrTooLarge
		}
		total += f.UncompressedSize64
		if total > maxTotalBytes {
			return docxArchiveParts{}, ErrTooLarge
		}

		switch name {
		case documentPart:
			parts.document = f
		case "[Content_Types].xml":
			parts.contentTypes = f
		case "_rels/.rels":
			parts.rootRelationships = f
		}
		if strings.HasSuffix(lower, ".rels") {
			parts.relationshipParts = append(parts.relationshipParts, f)
		}
	}
	if doc == nil || contentTypes == nil || rootRelationships == nil {
		return docxArchiveParts{}, ErrInvalidDOCX
	}
	return parts, nil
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
