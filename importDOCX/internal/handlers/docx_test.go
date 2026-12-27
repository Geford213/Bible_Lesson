package handlers

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadDOCXUploadRequiresMultipartBoundary(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/staff/admin/import/docx/preview", strings.NewReader(""))
	request.Header.Set("Content-Type", "multipart/form-data")
	recorder := httptest.NewRecorder()

	if _, ok := readDOCXUpload(recorder, request); ok {
		t.Fatal("readDOCXUpload() accepted multipart content without a boundary")
	}
	if recorder.Code != http.StatusUnsupportedMediaType ||
		!strings.Contains(recorder.Body.String(), "content_type_must_be_multipart") {
		t.Fatalf("response = (%d, %q), want 415 content_type_must_be_multipart", recorder.Code, recorder.Body.String())
	}
}

func TestReadDOCXUploadParsesBoundaryAndRequiresDocumentField(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("upload", "lesson.docx")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "not-a-docx-but-a-valid-multipart-part"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/v1/staff/admin/import/docx/preview", bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()

	if _, ok := readDOCXUpload(recorder, request); ok {
		t.Fatal("readDOCXUpload() accepted a file part with the wrong form field")
	}
	if recorder.Code != http.StatusBadRequest ||
		!strings.Contains(recorder.Body.String(), "docx_file_required") {
		t.Fatalf("response = (%d, %q), want 400 docx_file_required", recorder.Code, recorder.Body.String())
	}
}

func TestReadDOCXUploadRejectsNonMultipartContent(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/staff/admin/import/docx/preview", strings.NewReader("raw-docx"))
	request.Header.Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	recorder := httptest.NewRecorder()

	if _, ok := readDOCXUpload(recorder, request); ok {
		t.Fatal("readDOCXUpload() accepted a non-multipart upload")
	}
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnsupportedMediaType)
	}
}
