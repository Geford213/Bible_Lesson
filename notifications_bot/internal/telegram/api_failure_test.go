package telegram

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testHTTPClient(baseURL string) *HTTPClient {
	return &HTTPClient{token: "123456:secret-token-value", baseURL: baseURL, httpClient: &http.Client{}}
}

func TestTelegramAPIServerFailureIsReturnedWithoutLeakingBotToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":500,"description":"temporary Telegram failure"}`))
	}))
	defer server.Close()

	_, err := testHTTPClient(server.URL).GetMe(context.Background())
	if err == nil {
		t.Fatal("GetMe() succeeded for Telegram HTTP 500")
	}
	if strings.Contains(err.Error(), "secret-token-value") {
		t.Fatalf("Telegram error leaked the bot token: %v", err)
	}
}

func TestTelegramAPIHonorsCallerDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer func() {
		// Server.Close waits for active handlers but does not forcibly close
		// their connections. Explicitly close the client connection so the
		// handler's request context is cancelled even on runners where the
		// transport keeps the timed-out connection alive briefly.
		server.CloseClientConnections()
		server.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := testHTTPClient(server.URL).GetMe(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("GetMe() error = %v, want context deadline exceeded", err)
	}
}
