package telegraph

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

func TestNewClientRequiresAccessToken(t *testing.T) {
	if _, err := NewClient("", nil); err == nil {
		t.Fatal("expected missing access token to be rejected")
	}
}

func TestClientCreatePageSendsFormAndReturnsCanonicalURL(t *testing.T) {
	const token = "test-secret"
	const content = `[{"tag":"p","children":["1. Полный текст"]}]`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/createPage" {
			t.Errorf("request = %s %s, want POST /createPage", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		if r.Form.Get("access_token") != token {
			t.Errorf("access_token = %q", r.Form.Get("access_token"))
		}
		if r.Form.Get("title") != "Иоанна — глава 3" {
			t.Errorf("title = %q", r.Form.Get("title"))
		}
		if r.Form.Get("content") != content {
			t.Errorf("content = %q", r.Form.Get("content"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":     true,
			"result": map[string]string{"url": "https://telegra.ph/John-3-01-01"},
		})
	}))
	defer server.Close()

	client, err := NewClientWithEndpoint(token, server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	pageURL, err := client.CreatePage(context.Background(), "Иоанна — глава 3", []byte(content))
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if pageURL != "https://telegra.ph/John-3-01-01" {
		t.Fatalf("page URL = %q", pageURL)
	}
}

func TestClientRejectsNonTelegraphURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"result":{"url":"https://example.com/not-telegraph"}}`))
	}))
	defer server.Close()

	client, err := NewClientWithEndpoint("secret", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CreatePage(context.Background(), "Глава", []byte(`[]`)); !errors.Is(err, domain.ErrInvalidTelegraphLink) {
		t.Fatalf("expected ErrInvalidTelegraphLink, got %v", err)
	}
}

func TestClientDoesNotExposeTokenOrAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":false,"error":"invalid access token"}`))
	}))
	defer server.Close()

	client, err := NewClientWithEndpoint("top-secret-token", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CreatePage(context.Background(), "Глава", []byte(`[]`))
	if err == nil || strings.Contains(err.Error(), "top-secret-token") || strings.Contains(err.Error(), "invalid access token") {
		t.Fatalf("expected sanitized error, got %v", err)
	}
}

func TestClientRejectsOversizedAndInvalidContent(t *testing.T) {
	client, err := NewClientWithEndpoint("secret", "http://127.0.0.1:7777", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CreatePage(context.Background(), "Глава", []byte(strings.Repeat("x", maxContentBytes+1))); err == nil {
		t.Fatal("expected oversized content to be rejected")
	}
	if _, err := client.CreatePage(context.Background(), "Глава", []byte("{invalid")); err == nil {
		t.Fatal("expected invalid JSON content to be rejected")
	}
}

func TestClientRejectsInvalidResponseJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{invalid"))
	}))
	defer server.Close()

	client, err := NewClientWithEndpoint("secret", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CreatePage(context.Background(), "Глава", []byte(`[]`)); err == nil {
		t.Fatal("expected invalid response JSON to be rejected")
	}
}
