package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/coder/websocket"
)

type fakeRealtimeConversationAPI struct {
	events chan struct{}
}

func (f *fakeRealtimeConversationAPI) ListForCurator(context.Context, int64) ([]domain.ConversationSummary, error) {
	return nil, nil
}

func (f *fakeRealtimeConversationAPI) ListMessagesForCurator(context.Context, int64, int64, int64, int) ([]domain.ConversationMessage, error) {
	return nil, nil
}

func (f *fakeRealtimeConversationAPI) SendCuratorMessage(context.Context, int64, int64, string) (domain.ConversationMessage, error) {
	return domain.ConversationMessage{}, nil
}

func (f *fakeRealtimeConversationAPI) MarkReadForCurator(context.Context, int64, int64) (int64, error) {
	return 0, nil
}

func (f *fakeRealtimeConversationAPI) UnreadCountForCurator(context.Context, int64) (int64, error) {
	return 0, nil
}

func (f *fakeRealtimeConversationAPI) SubscribeConversationEvents() (<-chan struct{}, func()) {
	return f.events, func() {}
}

type realtimeStaffSessionAuthAPI struct {
	mu       sync.RWMutex
	identity domain.StaffSessionIdentity
	err      error
}

func (f *realtimeStaffSessionAuthAPI) Login(context.Context, string, string) (staffLoginResult, error) {
	return staffLoginResult{}, nil
}

func (f *realtimeStaffSessionAuthAPI) AuthenticateSession(context.Context, string) (staffSessionIdentity, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.err != nil {
		return staffSessionIdentity{}, f.err
	}
	if !f.identity.ExpiresAt.After(time.Now()) ||
		f.identity.LastSeenAt.IsZero() || time.Since(f.identity.LastSeenAt) >= time.Hour {
		return staffSessionIdentity{}, errInvalidStaffSession
	}
	return staffSessionIdentity{
		StaffID: f.identity.StaffID, DisplayName: f.identity.DisplayName, Email: f.identity.Email,
		Roles: append([]string(nil), f.identity.Roles...), ExpiresAt: f.identity.ExpiresAt,
		LastSeenAt: f.identity.LastSeenAt, MustChangePassword: f.identity.MustChangePassword,
		MFAAuthenticated: f.identity.MFAAuthenticated,
	}, nil
}

func (f *realtimeStaffSessionAuthAPI) Logout(context.Context, string) error {
	return nil
}

func (f *realtimeStaffSessionAuthAPI) invalidateSession() {
	f.mu.Lock()
	f.err = errInvalidStaffSession
	f.mu.Unlock()
}

func (f *realtimeStaffSessionAuthAPI) setLastSeenAt(value time.Time) {
	f.mu.Lock()
	f.identity.LastSeenAt = value
	f.mu.Unlock()
}

func openRealtimeConversationWebSocket(
	t *testing.T,
) (*fakeRealtimeConversationAPI, *realtimeStaffSessionAuthAPI, *websocket.Conn) {
	t.Helper()
	conversations := &fakeRealtimeConversationAPI{events: make(chan struct{}, 2)}
	authAPI := &realtimeStaffSessionAuthAPI{identity: domain.StaffSessionIdentity{
		StaffID: 77, DisplayName: "Куратор", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour),
		LastSeenAt: time.Now(), MFAAuthenticated: true,
	}}
	handler := newHandlerWithManagementAndConversations(
		fakePinger{}, testLogger(), nil, authAPI, nil, nil, conversations, false, nil,
	)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	headers := make(http.Header)
	headers.Set("Origin", server.URL)
	headers.Set("Cookie", staffSessionCookieName+"=valid-session")
	websocketURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/v1/staff/conversations/events"

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	connection, response, err := websocket.Dial(ctx, websocketURL, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		if response != nil {
			t.Fatalf("open WebSocket: %v (HTTP %d)", err, response.StatusCode)
		}
		t.Fatalf("open WebSocket: %v", err)
	}
	t.Cleanup(func() { connection.CloseNow() })
	return conversations, authAPI, connection
}

func readConversationRefresh(t *testing.T, connection *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	messageType, payload, err := connection.Read(ctx)
	if err != nil {
		t.Fatalf("read WebSocket refresh event: %v", err)
	}
	if messageType != websocket.MessageText {
		t.Fatalf("WebSocket message type = %v, want text", messageType)
	}
	var event struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(payload, &event); err != nil {
		t.Fatalf("decode refresh event: %v", err)
	}
	if event.Type != "conversation_changed" {
		t.Fatalf("event type = %q, want conversation_changed", event.Type)
	}
	if strings.Contains(string(payload), "Помогите") || len(payload) > 100 {
		t.Fatalf("WebSocket must contain only a refresh signal, got %q", payload)
	}
}

func expectConversationWebSocketSessionClose(t *testing.T, connection *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _, err := connection.Read(ctx)
	if err == nil {
		t.Fatal("WebSocket remained open after the staff session became invalid")
	}
	if status := websocket.CloseStatus(err); status != websocket.StatusPolicyViolation {
		t.Fatalf("WebSocket close status = %v, want %v (error: %v)", status, websocket.StatusPolicyViolation, err)
	}
}

func TestStaffConversationWebSocketStreamsRefreshSignals(t *testing.T) {
	conversations, _, connection := openRealtimeConversationWebSocket(t)
	conversations.events <- struct{}{}
	readConversationRefresh(t, connection)
}

func TestStaffConversationWebSocketClosesAfterSessionRevocation(t *testing.T) {
	_, authAPI, connection := openRealtimeConversationWebSocket(t)
	authAPI.invalidateSession()
	expectConversationWebSocketSessionClose(t, connection)
}

func TestStaffConversationWebSocketRechecksSessionBetweenEvents(t *testing.T) {
	conversations, authAPI, connection := openRealtimeConversationWebSocket(t)
	conversations.events <- struct{}{}
	readConversationRefresh(t, connection)

	authAPI.invalidateSession()
	conversations.events <- struct{}{}
	expectConversationWebSocketSessionClose(t, connection)
}

func TestStaffConversationWebSocketClosesAfterIdleTimeout(t *testing.T) {
	_, authAPI, connection := openRealtimeConversationWebSocket(t)
	authAPI.setLastSeenAt(time.Now().Add(-61 * time.Minute))
	expectConversationWebSocketSessionClose(t, connection)
}

func TestStaffConversationWebSocketClosesWhenStaffAccountIsDeactivated(t *testing.T) {
	_, authAPI, connection := openRealtimeConversationWebSocket(t)
	// A deactivated account is excluded by GetActiveSessionByTokenHash.
	authAPI.invalidateSession()
	expectConversationWebSocketSessionClose(t, connection)
}

func TestStaffConversationWebSocketClosesAfterAdministrativeSessionRevocation(t *testing.T) {
	_, authAPI, connection := openRealtimeConversationWebSocket(t)
	// Administrative session revocation sets revoked_at and makes authentication fail.
	authAPI.invalidateSession()
	expectConversationWebSocketSessionClose(t, connection)
}

func TestStaffConversationWebSocketRejectsCrossOrigin(t *testing.T) {
	conversations := &fakeRealtimeConversationAPI{events: make(chan struct{}, 1)}
	authAPI := &fakeStaffAuthAPI{authIdentity: domain.StaffSessionIdentity{
		StaffID: 77, Email: "curator@example.test", Roles: []string{"curator"},
		ExpiresAt:        time.Now().Add(time.Hour),
		MFAAuthenticated: true,
	}}
	handler := newHandlerWithManagementAndConversations(
		fakePinger{}, testLogger(), nil, authAPI, nil, nil, conversations, false, nil,
	)
	request := httptest.NewRequest(http.MethodGet, "http://panel.example.test/api/v1/staff/conversations/events", nil)
	request.Header.Set("Origin", "https://attacker.example")
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: "valid-session"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d, want %d; body=%s", recorder.Code, http.StatusForbidden, recorder.Body.String())
	}
}
