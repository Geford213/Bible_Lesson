package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestCloseWebSocketConnectionsClosesHijackedConnection(t *testing.T) {
	serverState := &Server{webSockets: make(map[*websocket.Conn]struct{})}
	accepted := make(chan struct{})
	handlerDone := make(chan struct{})

	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		unregister := serverState.registerWebSocket(conn)
		defer unregister()
		defer conn.CloseNow()
		close(accepted)
		<-conn.CloseRead(r.Context()).Done()
		close(handlerDone)
	}))
	defer httpServer.Close()

	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	clientConn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial WebSocket: %v", err)
	}
	defer clientConn.CloseNow()

	select {
	case <-accepted:
	case <-ctx.Done():
		t.Fatal("server did not accept WebSocket connection")
	}

	if err := serverState.closeWebSocketConnections(); err != nil {
		t.Fatalf("closeWebSocketConnections() error: %v", err)
	}
	select {
	case <-handlerDone:
	case <-time.After(time.Second):
		t.Fatal("hijacked WebSocket handler did not exit after shutdown")
	}
}
