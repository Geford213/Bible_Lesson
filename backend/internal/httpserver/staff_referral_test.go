package httpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

const testStaffReferralCode = "c_" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const testStaffCuratorOnlyReferralCode = "k_" + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

type fakeStaffReferralLinkAPI struct {
	result      domain.StaffReferralCode
	err         error
	readCalls   int
	createCalls int
	staffID     int64

	lessonResult   domain.StaffLessonReferralLink
	lessonErr      error
	lessonCalls    int
	lessonStaffID  int64
	lessonCourseID int64
	lessonID       int64
}

func (f *fakeStaffReferralLinkAPI) GetReferralCode(_ context.Context, staffID int64) (domain.StaffReferralCode, error) {
	f.readCalls++
	f.staffID = staffID
	return f.result, f.err
}

func (f *fakeStaffReferralLinkAPI) GetOrCreateReferralCode(_ context.Context, staffID int64) (domain.StaffReferralCode, error) {
	f.createCalls++
	f.staffID = staffID
	return f.result, f.err
}

func (f *fakeStaffReferralLinkAPI) CreateLessonReferralLink(
	_ context.Context, staffID, courseID, lessonID int64,
) (domain.StaffLessonReferralLink, error) {
	f.lessonCalls++
	f.lessonStaffID, f.lessonCourseID, f.lessonID = staffID, courseID, lessonID
	return f.lessonResult, f.lessonErr
}

type fakeTelegramBotUsernameProvider struct {
	username string
	err      error
	calls    int
}

func (f *fakeTelegramBotUsernameProvider) GetBotUsername(context.Context) (string, error) {
	f.calls++
	return f.username, f.err
}

const referralTestCSRFToken = "referral-link-test-csrf-token"

func referralLinkTestHandler(identity domain.StaffSessionIdentity, referrals *fakeStaffReferralLinkAPI, username *fakeTelegramBotUsernameProvider) http.Handler {
	identity.CSRFTokenHash = sha256.Sum256([]byte(referralTestCSRFToken))
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	return NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
		fakePinger{}, testLogger(), nil, authAPI, nil, nil, nil, nil, nil,
		referrals, username, newStaffLoginLimiter(), true,
	)
}

func referralLinkRequest(handler http.Handler, method string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "https://staff.example.test/api/v1/staff/referral-link", nil)
	request.Header.Set("Origin", "https://staff.example.test")
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "session-token"})
	if isUnsafeMethod(method) {
		request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: referralTestCSRFToken})
		request.Header.Set("X-CSRF-Token", referralTestCSRFToken)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func lessonReferralLinkRequest(handler http.Handler, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "https://staff.example.test/api/v1/staff/referral-link/lesson", strings.NewReader(body))
	request.Header.Set("Origin", "https://staff.example.test")
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "session-token"})
	request.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: referralTestCSRFToken})
	request.Header.Set("X-CSRF-Token", referralTestCSRFToken)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestCuratorCanGetPersonalTelegramReferralLink(t *testing.T) {
	referrals := &fakeStaffReferralLinkAPI{
		result: domain.StaffReferralCode{StaffID: 42, Code: testStaffReferralCode, CuratorOnlyCode: testStaffCuratorOnlyReferralCode},
	}
	username := &fakeTelegramBotUsernameProvider{username: "BibleStudyBot"}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := referralLinkRequest(handler, http.MethodGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	var body staffReferralLinkResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode referral link response: %v", err)
	}
	if body.Code != testStaffReferralCode {
		t.Fatalf("referral code = %q, want secure random test referral code", body.Code)
	}
	if body.URL != "https://t.me/BibleStudyBot?start="+testStaffReferralCode {
		t.Fatalf("choice referral URL = %q, want Telegram deep link", body.URL)
	}
	if body.CuratorOnlyCode != testStaffCuratorOnlyReferralCode ||
		body.CuratorOnlyURL != "https://t.me/BibleStudyBot?start="+testStaffCuratorOnlyReferralCode {
		t.Fatalf("curator-only referral link = %+v, want a separate Telegram deep link", body)
	}
	if len(body.Code) > 64 {
		t.Fatalf("Telegram start parameter length = %d, want at most 64", len(body.Code))
	}
	if referrals.readCalls != 1 || referrals.createCalls != 0 || referrals.staffID != 42 {
		t.Fatalf("GET must use read-only referral lookup: readCalls=%d createCalls=%d staffID=%d",
			referrals.readCalls, referrals.createCalls, referrals.staffID)
	}
	if username.calls != 1 {
		t.Fatalf("bot username lookups = %d, want 1", username.calls)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("referral link response must not be cached")
	}
}

func TestReferralEndpointDoesNotEmitOverlongTelegramStartLink(t *testing.T) {
	tooLongCode := testStaffReferralCode + "aa"
	referrals := &fakeStaffReferralLinkAPI{
		result: domain.StaffReferralCode{StaffID: 42, Code: tooLongCode, CuratorOnlyCode: testStaffCuratorOnlyReferralCode},
	}
	username := &fakeTelegramBotUsernameProvider{username: "BibleStudyBot"}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := referralLinkRequest(handler, http.MethodGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var body staffReferralLinkResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode referral link response: %v", err)
	}
	if body.URL != "" {
		t.Fatalf("overlong Telegram start parameter produced a broken URL: %q", body.URL)
	}
	if body.CuratorOnlyURL != "https://t.me/BibleStudyBot?start="+testStaffCuratorOnlyReferralCode {
		t.Fatalf("invalid choice link must not prevent the valid curator-only link: %+v", body)
	}
}

func TestAdministratorCanGetPersonalTelegramReferralLink(t *testing.T) {
	referrals := &fakeStaffReferralLinkAPI{
		result: domain.StaffReferralCode{StaffID: 7, Code: testStaffReferralCode, CuratorOnlyCode: testStaffCuratorOnlyReferralCode},
	}
	username := &fakeTelegramBotUsernameProvider{username: "BibleStudyBot"}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 7, DisplayName: "Администратор", Email: "admin@example.test",
		Roles: []string{"administrator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := referralLinkRequest(handler, http.MethodGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var body staffReferralLinkResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode referral link response: %v", err)
	}
	if body.Code != testStaffReferralCode ||
		body.URL != "https://t.me/BibleStudyBot?start="+testStaffReferralCode ||
		body.CuratorOnlyCode != testStaffCuratorOnlyReferralCode ||
		body.CuratorOnlyURL != "https://t.me/BibleStudyBot?start="+testStaffCuratorOnlyReferralCode {
		t.Fatalf("administrator referral response = %+v, want both personal Telegram deep links", body)
	}
	if referrals.readCalls != 1 || referrals.createCalls != 0 || referrals.staffID != 7 || username.calls != 1 {
		t.Fatalf("administrator referral lookup did not use the authenticated staff ID: read=%d create=%d staffID=%d username=%d",
			referrals.readCalls, referrals.createCalls, referrals.staffID, username.calls)
	}
}

func TestReferralCodeRemainsAvailableWhenTelegramUsernameLookupFails(t *testing.T) {
	referrals := &fakeStaffReferralLinkAPI{
		result: domain.StaffReferralCode{StaffID: 42, Code: testStaffReferralCode, CuratorOnlyCode: testStaffCuratorOnlyReferralCode},
	}
	username := &fakeTelegramBotUsernameProvider{err: errors.New("Telegram temporarily unavailable")}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := referralLinkRequest(handler, http.MethodGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var body staffReferralLinkResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode referral link response: %v", err)
	}
	if body.Code != testStaffReferralCode || body.URL != "" {
		t.Fatalf("response = %+v, want code without URL while Telegram is unavailable", body)
	}
}

func TestHeadReferralLinkIsReadOnly(t *testing.T) {
	referrals := &fakeStaffReferralLinkAPI{
		result: domain.StaffReferralCode{StaffID: 42, Code: testStaffReferralCode, CuratorOnlyCode: testStaffCuratorOnlyReferralCode},
	}
	username := &fakeTelegramBotUsernameProvider{username: "BibleStudyBot"}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := referralLinkRequest(handler, http.MethodHead)
	if recorder.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if referrals.readCalls != 1 || referrals.createCalls != 0 || username.calls != 1 {
		t.Fatalf("HEAD must only read an existing code: read=%d create=%d username=%d",
			referrals.readCalls, referrals.createCalls, username.calls)
	}
}

func TestGetReferralLinkDoesNotCreateMissingCode(t *testing.T) {
	referrals := &fakeStaffReferralLinkAPI{err: domain.ErrNotFound}
	username := &fakeTelegramBotUsernameProvider{username: "BibleStudyBot"}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := referralLinkRequest(handler, http.MethodGet)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("GET missing referral status = %d, want 404; body=%s", recorder.Code, recorder.Body.String())
	}
	if referrals.readCalls != 1 || referrals.createCalls != 0 || username.calls != 0 {
		t.Fatalf("GET for missing code must not create it: read=%d create=%d username=%d",
			referrals.readCalls, referrals.createCalls, username.calls)
	}
}

func TestPostReferralLinkExplicitlyCreatesCode(t *testing.T) {
	referrals := &fakeStaffReferralLinkAPI{
		result: domain.StaffReferralCode{StaffID: 42, Code: testStaffReferralCode, CuratorOnlyCode: testStaffCuratorOnlyReferralCode},
	}
	username := &fakeTelegramBotUsernameProvider{username: "BibleStudyBot"}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := referralLinkRequest(handler, http.MethodPost)
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if referrals.readCalls != 0 || referrals.createCalls != 1 || username.calls != 1 {
		t.Fatalf("POST must use create operation once: read=%d create=%d username=%d",
			referrals.readCalls, referrals.createCalls, username.calls)
	}
}


func TestCuratorCanCreateTelegramLinkForSelectedLesson(t *testing.T) {
	lessonCode := "l_" + strings.Repeat("c", 62)
	referrals := &fakeStaffReferralLinkAPI{
		lessonResult: domain.StaffLessonReferralLink{
			Code: lessonCode, CourseID: 10, CourseTitle: "Основы Библии",
			LessonID: 100, LessonTitle: "Начало изучения",
		},
	}
	username := &fakeTelegramBotUsernameProvider{username: "BibleStudyBot"}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := lessonReferralLinkRequest(handler, `{"course_id":10,"lesson_id":100}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	var body staffLessonReferralLinkResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode lesson referral response: %v", err)
	}
	if body.Code != lessonCode ||
		body.URL != "https://t.me/BibleStudyBot?start="+lessonCode ||
		body.CourseID != 10 || body.CourseTitle != "Основы Библии" ||
		body.LessonID != 100 || body.LessonTitle != "Начало изучения" {
		t.Fatalf("unexpected lesson referral response: %+v", body)
	}
	if referrals.lessonCalls != 1 || referrals.lessonStaffID != 42 ||
		referrals.lessonCourseID != 10 || referrals.lessonID != 100 {
		t.Fatalf("lesson referral was not scoped to the authenticated curator and selected lesson: %+v", referrals)
	}
	if username.calls != 1 {
		t.Fatalf("bot username lookups = %d, want 1", username.calls)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("lesson referral response must not be cached")
	}
}

func TestLessonReferralEndpointRejectsInvalidIDsBeforeCreatingLink(t *testing.T) {
	referrals := &fakeStaffReferralLinkAPI{}
	username := &fakeTelegramBotUsernameProvider{username: "BibleStudyBot"}
	handler := referralLinkTestHandler(domain.StaffSessionIdentity{
		StaffID: 42, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}, referrals, username)

	recorder := lessonReferralLinkRequest(handler, `{"course_id":0,"lesson_id":100}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid request status = %d, want 400; body=%s", recorder.Code, recorder.Body.String())
	}
	if referrals.lessonCalls != 0 || username.calls != 0 {
		t.Fatalf("invalid IDs must not reach service or Telegram: service=%d username=%d", referrals.lessonCalls, username.calls)
	}
}
