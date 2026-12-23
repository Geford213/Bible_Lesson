package httpserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

const (
	maxDOCXUploadBytes       = 8 << 20
	maxDOCXMultipartOverhead = 64 << 10
	maxDOCXImportErrorRunes  = 300
)

var (
	// These transport-level markers let the Composition Root classify document
	// adapter failures without making HTTP depend on the DOCX implementation.
	ErrDOCXUploadTooLarge    = errors.New("DOCX upload exceeds the size limit")
	ErrInvalidDOCX           = errors.New("uploaded file is not a valid DOCX document")
	ErrInvalidLessonDocument = errors.New("DOCX does not contain a valid lesson")
)

type staffDocumentAuthoringAPI interface {
	ExtractLessonDocumentText(io.Reader) (string, error)
	ImportLessonDocument(context.Context, int64, io.Reader, int64) (domain.Lesson, error)
}

type staffDOCXPreviewResponse struct {
	Text       string `json:"text"`
	Characters int    `json:"characters"`
}

type staffDOCXImportErrorResponse struct {
	Error  string `json:"error"`
	Detail string `json:"detail,omitempty"`
}

// staffPreviewDOCX delegates OOXML parsing to the Content & Catalog document adapter.
func (h handlers) staffPreviewDOCX(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	document, ok := readStaffDOCXUpload(w, r)
	if !ok {
		return
	}
	documentAPI, ok := h.authoring.(staffDocumentAuthoringAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "docx_import_unavailable"})
		return
	}
	text, err := documentAPI.ExtractLessonDocumentText(bytes.NewReader(document))
	if err != nil {
		if writeDOCXApplicationError(w, err) {
			return
		}
		h.writeAPIError(w, err, "прочитать DOCX для предварительного просмотра")
		return
	}
	writeJSON(w, http.StatusOK, staffDOCXPreviewResponse{
		Text: text, Characters: utf8.RuneCountInString(text),
	})
}

// staffImportDOCX delegates parsing, validation and draft creation to one application use case.
func (h handlers) staffImportDOCX(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	document, ok := readStaffDOCXUpload(w, r)
	if !ok {
		return
	}
	documentAPI, ok := h.authoring.(staffDocumentAuthoringAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "docx_import_unavailable"})
		return
	}
	lesson, err := documentAPI.ImportLessonDocument(
		r.Context(), courseID, bytes.NewReader(document), identity.StaffID,
	)
	if err != nil {
		if writeDOCXApplicationError(w, err) {
			return
		}
		h.writeAPIError(w, err, "импортировать черновик урока")
		return
	}
	writeJSON(w, http.StatusCreated, toLessonResponse(lesson))
}

// readStaffDOCXUpload applies the bounded, single-file multipart policy. The
// application adapter remains solely responsible for ZIP/OOXML parsing and limits.
func readStaffDOCXUpload(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_multipart"})
		return nil, false
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxDOCXUploadBytes+maxDOCXMultipartOverhead)
	reader, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_multipart"})
		return nil, false
	}
	part, err := reader.NextRawPart()
	if err != nil {
		writeDOCXUploadError(w, err)
		return nil, false
	}
	if part.FormName() != "document" || part.FileName() == "" || !strings.EqualFold(filepath.Ext(part.FileName()), ".docx") {
		_ = part.Close()
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "docx_file_required"})
		return nil, false
	}
	if strings.TrimSpace(part.Header.Get("Content-Transfer-Encoding")) != "" {
		_ = part.Close()
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "unsupported_file_transfer_encoding"})
		return nil, false
	}

	document, readErr := io.ReadAll(io.LimitReader(part, maxDOCXUploadBytes+1))
	closeErr := part.Close()
	if closeErr != nil {
		writeDOCXUploadError(w, closeErr)
		return nil, false
	}
	if readErr != nil {
		writeDOCXUploadError(w, readErr)
		return nil, false
	}
	if len(document) > maxDOCXUploadBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "file_too_large"})
		return nil, false
	}
	if _, err := reader.NextRawPart(); err != io.EOF {
		if err != nil {
			writeDOCXUploadError(w, err)
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "exactly_one_file_required"})
		}
		return nil, false
	}
	return document, true
}

func writeDOCXApplicationError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, ErrDOCXUploadTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "file_too_large"})
	case errors.Is(err, ErrInvalidDOCX):
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_docx"})
	case errors.Is(err, ErrInvalidLessonDocument):
		detail := []rune(err.Error())
		if len(detail) > maxDOCXImportErrorRunes {
			detail = detail[:maxDOCXImportErrorRunes]
		}
		writeJSON(w, http.StatusBadRequest, staffDOCXImportErrorResponse{
			Error: "invalid_lesson_document", Detail: string(detail),
		})
	default:
		return false
	}
	return true
}

func writeDOCXUploadError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		return
	}
	writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_multipart"})
}
