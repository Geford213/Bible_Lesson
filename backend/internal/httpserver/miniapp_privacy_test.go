package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

type miniAppPrivacyStudentRegistrar struct {
	miniAppTestStudentRegistrar
	exportData    json.RawMessage
	exportErr     error
	deleteErr     error
	exportID      int64
	deleteID      int64
	exports       int
	deletions     int
	accountStatus string
}

func (s *miniAppPrivacyStudentRegistrar) ExportPersonalData(_ context.Context, studentID int64) (json.RawMessage, error) {
	s.exports++
	s.exportID = studentID
	return s.exportData, s.exportErr
}

func (s *miniAppPrivacyStudentRegistrar) DeletePersonalData(_ context.Context, studentID int64) error {
	s.deletions++
	s.deleteID = studentID
	return s.deleteErr
}

func (s *miniAppPrivacyStudentRegistrar) GetByTelegramID(_ context.Context, telegramID int64) (identityapi.StudentIdentity, error) {
	status := s.accountStatus
	if status == "" {
		status = "active"
	}
	return identityapi.StudentIdentity{ID: 42, TelegramID: telegramID, DisplayName: "Privacy test", AccountStatus: status}, nil
}

func newMiniAppPrivacyTestSession(t *testing.T, botToken string) (*fakeMiniAppSessionStore, string, string) {
	t.Helper()
	initData := makeMiniAppInitData(
		botToken,
		`{"id":123456789,"first_name":"Privacy test"}`,
		time.Now().UTC(),
	)
	user, err := validateTelegramWebAppInitData(initData, botToken, time.Now())
	if err != nil {
		t.Fatalf("validate test Telegram initData: %v", err)
	}
	sessions := &fakeMiniAppSessionStore{}
	token, _, err := sessions.CreateFromInitData(context.Background(), user, initData)
	if err != nil {
		t.Fatalf("create test Mini App session: %v", err)
	}
	return sessions, token, initData
}

func TestMiniAppPersonalDataExportReturnsOwnedJSONAttachment(t *testing.T) {
	const botToken = "privacy-export-test-token"
	sessions, token, initData := newMiniAppPrivacyTestSession(t, botToken)
	students := &miniAppPrivacyStudentRegistrar{
		exportData:    json.RawMessage(`{"profile":{"display_name":"Privacy test"},"answers":[]}`),
		accountStatus: "inactive",
	}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: students, PersonalData: students, Sessions: sessions,
	})

	request := httptest.NewRequest(
		http.MethodGet,
		"https://mini.example.test/api/v1/miniapp/privacy/export",
		nil,
	)
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%s, want 200", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", response.Header().Get("Content-Type"))
	}
	if !strings.Contains(response.Header().Get("Content-Disposition"), "bible-lesson-personal-data.json") {
		t.Fatalf("Content-Disposition = %q", response.Header().Get("Content-Disposition"))
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", response.Header().Get("Cache-Control"))
	}
	if !json.Valid(response.Body.Bytes()) || !strings.Contains(response.Body.String(), "Privacy test") {
		t.Fatalf("export body is not the expected JSON data: %s", response.Body.String())
	}
	if students.exports != 1 || students.exportID != 42 {
		t.Fatalf("export called %d times for student %d, want 1 call for authenticated student 42", students.exports, students.exportID)
	}
}

func TestMiniAppPersonalDataDeletionRequiresExplicitConfirmation(t *testing.T) {
	const botToken = "privacy-delete-confirm-test-token"
	sessions, token, initData := newMiniAppPrivacyTestSession(t, botToken)
	students := &miniAppPrivacyStudentRegistrar{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: students, PersonalData: students, Sessions: sessions,
	})

	request := httptest.NewRequest(
		http.MethodDelete,
		"https://mini.example.test/api/v1/miniapp/privacy/data",
		strings.NewReader(`{"confirmation":"delete"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://mini.example.test")
	request.Header.Set(miniAppInitDataHeader, initData)
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("unconfirmed deletion status=%d body=%s, want 400", response.Code, response.Body.String())
	}
	if students.deletions != 0 || sessions.revoked {
		t.Fatalf("unconfirmed request deleted=%d revoked_session=%v", students.deletions, sessions.revoked)
	}
}

func TestMiniAppPersonalDataDeletionUsesAuthenticatedStudentAndRevokesSession(t *testing.T) {
	const botToken = "privacy-delete-test-token"
	sessions, token, initData := newMiniAppPrivacyTestSession(t, botToken)
	students := &miniAppPrivacyStudentRegistrar{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: students, PersonalData: students, Sessions: sessions, CookieSecure: true,
	})

	request := httptest.NewRequest(
		http.MethodDelete,
		"https://mini.example.test/api/v1/miniapp/privacy/data",
		strings.NewReader(`{"confirmation":"DELETE"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://mini.example.test")
	request.Header.Set(miniAppInitDataHeader, initData)
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("confirmed deletion status=%d body=%s, want 204", response.Code, response.Body.String())
	}
	if students.deletions != 1 || students.deleteID != 42 {
		t.Fatalf("deletion called %d times for student %d, want 1 call for authenticated student 42", students.deletions, students.deleteID)
	}
	if !sessions.revoked {
		t.Fatal("Mini App session must be revoked after a confirmed deletion")
	}
	cleared := false
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == miniAppSessionCookieName && cookie.MaxAge < 0 && cookie.Secure {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("deletion response must clear the secure Mini App session cookie")
	}
}

func TestMiniAppPersonalDataDeletionDoesNotDeleteWhenSessionRevocationFails(t *testing.T) {
	const botToken = "privacy-delete-redis-error-token"
	sessions, token, initData := newMiniAppPrivacyTestSession(t, botToken)
	sessions.revokeErr = errors.New("Redis unavailable")
	students := &miniAppPrivacyStudentRegistrar{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: students, PersonalData: students, Sessions: sessions,
	})

	request := httptest.NewRequest(
		http.MethodDelete,
		"https://mini.example.test/api/v1/miniapp/privacy/data",
		strings.NewReader(`{"confirmation":"DELETE"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://mini.example.test")
	request.Header.Set(miniAppInitDataHeader, initData)
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("Redis failure status=%d body=%s, want 503", response.Code, response.Body.String())
	}
	if students.deletions != 0 {
		t.Fatalf("database deletion was called %d times after Redis session revocation failed", students.deletions)
	}
}
