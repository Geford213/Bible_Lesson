package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

func newMiniAppReadOnlyTestSession(t *testing.T, botToken string, userID int64) (string, string, *fakeMiniAppSessionStore) {
	t.Helper()
	initData := makeMiniAppInitData(botToken,
		`{"id":1234567,"first_name":"Student A"}`, time.Now().UTC())
	user, err := validateTelegramWebAppInitData(initData, botToken, time.Now())
	if err != nil {
		t.Fatalf("validate Telegram initData: %v", err)
	}
	if userID > 0 {
		initData = makeMiniAppInitData(botToken,
			fmt.Sprintf(`{"id":%d,"first_name":"Student A"}`, userID), time.Now().UTC())
		user, err = validateTelegramWebAppInitData(initData, botToken, time.Now())
		if err != nil {
			t.Fatalf("validate Telegram initData for user %d: %v", userID, err)
		}
	}
	sessions := &fakeMiniAppSessionStore{}
	token, _, err := sessions.CreateFromInitData(context.Background(), user, initData)
	if err != nil {
		t.Fatalf("create Mini App session: %v", err)
	}
	return initData, token, sessions
}

func miniAppAuthorizedRequest(method, path, initData, token string) *http.Request {
	request := httptest.NewRequest(method, "https://mini.example.test"+path, nil)
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	request.Header.Set(miniAppInitDataHeader, initData)
	if isUnsafeMethod(method) {
		request.Header.Set("Origin", "https://mini.example.test")
	}
	return request
}

type miniAppReadOnlyConversationAPI struct {
	miniAppTestConversationAPI
	conversation      domain.Conversation
	getCalls          int
	getOrCreateCalls  int
	listMessagesCalls int
	markReadCalls     int
}

func (api *miniAppReadOnlyConversationAPI) GetForStudent(_ context.Context, studentID int64) (domain.Conversation, error) {
	api.getCalls++
	if api.conversation.ID == 0 {
		return domain.Conversation{}, domain.ErrNotFound
	}
	if api.conversation.StudentID != studentID {
		return domain.Conversation{}, domain.ErrNotFound
	}
	return api.conversation, nil
}

func (api *miniAppReadOnlyConversationAPI) GetOrCreateForStudent(_ context.Context, studentID int64) (domain.Conversation, error) {
	api.getOrCreateCalls++
	if api.conversation.ID == 0 {
		api.conversation = domain.Conversation{ID: 100, StudentID: studentID, Status: "active"}
	}
	return api.conversation, nil
}

func (api *miniAppReadOnlyConversationAPI) ListMessagesForStudent(
	_ context.Context, studentID, conversationID, beforeID int64, limit int,
) ([]domain.ConversationMessage, error) {
	api.listMessagesCalls++
	if studentID != api.conversation.StudentID || conversationID != api.conversation.ID {
		return nil, domain.ErrNotFound
	}
	return []domain.ConversationMessage{}, nil
}

func (api *miniAppReadOnlyConversationAPI) MarkReadForStudent(_ context.Context, studentID, conversationID int64) (int64, error) {
	api.markReadCalls++
	if studentID != api.conversation.StudentID || conversationID != api.conversation.ID {
		return 0, domain.ErrNotFound
	}
	return 1, nil
}

func TestMiniAppGETDoesNotRegisterStudentOrAssignCurator(t *testing.T) {
	const botToken = "miniapp-readonly-registration-test"
	initData, token, sessions := newMiniAppReadOnlyTestSession(t, botToken, 1234567)
	students := &miniAppIdentityCapturingStudentRegistrar{}
	assignments := &miniAppCapturingStudentAssignmentProvisioner{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: students, StudentAssignments: assignments,
		Conversations: miniAppTestConversationAPI{unreadCount: 2},
		Sessions:      sessions,
	})

	getRequest := miniAppAuthorizedRequest(http.MethodGet, "/api/v1/miniapp/conversation/unread", initData, token)
	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, getRequest)
	if getResponse.Code != http.StatusOK {
		t.Fatalf("GET unread status=%d body=%s, want 200", getResponse.Code, getResponse.Body.String())
	}
	if students.Calls != 0 || assignments.Calls != 0 || students.LookupCalls != 1 ||
		students.LookupTelegramID != 1234567 {
		t.Fatalf("GET must only look up the existing student: %+v", students)
	}

	registerRequest := miniAppAuthorizedRequest(http.MethodPost, "/api/v1/miniapp/registration", initData, token)
	registerResponse := httptest.NewRecorder()
	handler.ServeHTTP(registerResponse, registerRequest)
	if registerResponse.Code != http.StatusNoContent {
		t.Fatalf("registration POST status=%d body=%s, want 204", registerResponse.Code, registerResponse.Body.String())
	}
	if students.Calls != 1 || assignments.Calls != 1 || assignments.StudentID != 42 {
		t.Fatalf("explicit registration must ensure student and curator once: %+v", students)
	}
}

func TestMiniAppConversationGETDoesNotCreateOrMarkRead(t *testing.T) {
	const botToken = "miniapp-readonly-conversation-test"
	initData, token, sessions := newMiniAppReadOnlyTestSession(t, botToken, 1234567)
	conversations := &miniAppReadOnlyConversationAPI{
		conversation: domain.Conversation{ID: 100, StudentID: 42, Status: "active"},
	}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: miniAppTestStudentRegistrar{},
		Conversations: conversations, Sessions: sessions,
	})

	for _, route := range []string{
		"/api/v1/miniapp/conversation",
		"/api/v1/miniapp/conversation/messages?before_message_id=55",
	} {
		request := miniAppAuthorizedRequest(http.MethodGet, route, initData, token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s, want 200", route, response.Code, response.Body.String())
		}
	}
	if conversations.getCalls != 2 || conversations.listMessagesCalls != 2 ||
		conversations.getOrCreateCalls != 0 || conversations.markReadCalls != 0 {
		t.Fatalf("conversation GET mutated state: get=%d list=%d create=%d markRead=%d",
			conversations.getCalls, conversations.listMessagesCalls,
			conversations.getOrCreateCalls, conversations.markReadCalls)
	}

	readRequest := miniAppAuthorizedRequest(http.MethodPost, "/api/v1/miniapp/conversation/read", initData, token)
	readResponse := httptest.NewRecorder()
	handler.ServeHTTP(readResponse, readRequest)
	if readResponse.Code != http.StatusNoContent {
		t.Fatalf("explicit read POST status=%d body=%s, want 204", readResponse.Code, readResponse.Body.String())
	}
	if conversations.getOrCreateCalls != 1 || conversations.markReadCalls != 1 {
		t.Fatalf("explicit read POST did not perform the requested mutation: create=%d markRead=%d",
			conversations.getOrCreateCalls, conversations.markReadCalls)
	}
}

type miniAppReadOnlyLearningAPI struct {
	MiniAppLearningAPI
	listCalls int
	openCalls int
}

func (api *miniAppReadOnlyLearningAPI) ListLessonQuestions(
	context.Context, int64, int64,
) (service.LessonQuestionsState, error) {
	api.listCalls++
	return service.LessonQuestionsState{
		Progress: domain.Progress{Enrollment: domain.Enrollment{ID: 99, Status: "in_progress"}},
		Questions: []service.NavigationState{{
			Question: domain.LessonQuestion{
				ID: 55, QuestionNumber: 1, Prompt: "Проверка чтения", AnswerType: "text",
			},
		}},
	}, nil
}

func (api *miniAppReadOnlyLearningAPI) OpenQuestion(
	context.Context, int64, int64, int64,
) (service.NavigationState, error) {
	api.openCalls++
	return service.NavigationState{}, errors.New("OpenQuestion must not be used by GET")
}

func TestMiniAppQuestionGETDoesNotChangeCurrentQuestion(t *testing.T) {
	const botToken = "miniapp-readonly-question-test"
	initData, token, sessions := newMiniAppReadOnlyTestSession(t, botToken, 1234567)
	learning := &miniAppReadOnlyLearningAPI{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: miniAppTestStudentRegistrar{},
		Learning: learning, Sessions: sessions,
	})

	request := miniAppAuthorizedRequest(http.MethodGet,
		"/api/v1/miniapp/lesson-enrollments/99/questions/55", initData, token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("question GET status=%d body=%s, want 200", response.Code, response.Body.String())
	}
	if learning.listCalls != 1 || learning.openCalls != 0 {
		t.Fatalf("question GET should load saved state without moving position: list=%d open=%d",
			learning.listCalls, learning.openCalls)
	}
}
