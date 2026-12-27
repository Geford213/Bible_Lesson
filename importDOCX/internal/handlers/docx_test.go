package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/importDOCX/internal/client"
)


func TestAuthorizeAdministratorForwardsCSRFPairToAuth(t *testing.T) {
	var sawAuthRequest bool
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuthRequest = true
		if got := r.Header.Get("X-Internal-Service-Token"); got != "service-secret" {
			t.Errorf("internal token = %q, want service-secret", got)
		}
		if got := r.Header.Get("X-CSRF-Token"); got != "csrf-value" {
			t.Errorf("X-CSRF-Token = %q, want csrf-value", got)
		}
		cookies := r.Cookies()
		if len(cookies) != 1 || cookies[0].Name != staffCSRFCookieName || cookies[0].Value != "csrf-value" {
			t.Errorf("Auth cookies = %#v, want only staff_csrf=csrf-value", cookies)
		}
		if _, err := r.Cookie(staffSessionCookieName); err == nil {
			t.Error("raw staff_session cookie must not be forwarded to Auth")
		}
		var payload struct {
			SessionToken string `json:"session_token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode Auth request: %v", err)
		}
		if payload.SessionToken != "opaque-session" {
			t.Errorf("session_token = %q, want opaque-session", payload.SessionToken)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(client.StaffIdentity{
			StaffID: 42, Email: "admin@example.test", Roles: []string{"administrator"},
			ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
		})
	}))
	defer authServer.Close()

	auth, err := client.NewAuthClient(authServer.URL, "service-secret", authServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{auth: auth, logger: slog.Default()}
	req := httptest.NewRequest(http.MethodPost, "https://example.test/api/v1/staff/admin/import/docx/preview", nil)
	req.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "opaque-session"})
	req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "csrf-value"})
	req.Header.Set("X-CSRF-Token", "csrf-value")
	req.Header.Set("Origin", "https://example.test")
	response := httptest.NewRecorder()

	identity, ok := handler.authorizeAdministrator(response, req)
	if !ok || identity.StaffID != 42 {
		t.Fatalf("authorizeAdministrator = (%+v, %v), response=%d %s", identity, ok, response.Code, response.Body.String())
	}
	if !sawAuthRequest {
		t.Fatal("Auth Service was not called")
	}
}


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

