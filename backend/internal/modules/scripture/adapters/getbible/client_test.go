package getbible

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

func validResponse() chapterResponse {
	return chapterResponse{
		Translation:  "Synodal Translation (1876)",
		Abbreviation: "synodal",
		LanguageCode: "ru",
		BookNumber:   40,
		BookName:     "Матфей",
		Chapter:      4,
		Verses: []verse{
			{Chapter: 4, Number: 1, Text: "Первый стих."},
			{Chapter: 4, Number: 2, Text: "Второй стих."},
		},
	}
}

func TestClientFetchChapter(t *testing.T) {
	requestedPath := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(validResponse())
	}))
	defer server.Close()

	client, err := NewClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := domain.NewChapterReference(40, 4, "synodal")
	chapter, err := client.FetchChapter(context.Background(), ref)
	if err != nil {
		t.Fatalf("FetchChapter: %v", err)
	}
	if requestedPath != "/synodal/40/4.json" {
		t.Fatalf("requested path %q, want /synodal/40/4.json", requestedPath)
	}
	if chapter.BookName != "Матфей" || chapter.Reference != ref ||
		chapter.Source.Provider != "getbible" ||
		chapter.Source.Version != "Synodal Translation (1876)" {
		t.Fatalf("unexpected chapter: %+v", chapter)
	}
	if len(chapter.Verses) != 2 || chapter.Verses[1].Number != 2 || chapter.Verses[1].Text != "Второй стих." {
		t.Fatalf("unexpected verses: %+v", chapter.Verses)
	}
	if chapter.FetchedAt.IsZero() {
		t.Fatal("FetchedAt was not set")
	}
}

func TestClientRejectsWrongTranslation(t *testing.T) {
	response := validResponse()
	response.Translation = "Russian Synodal Revision"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	client, err := NewClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := domain.NewChapterReference(40, 4, "synodal")
	if _, err := client.FetchChapter(context.Background(), ref); err == nil {
		t.Fatal("expected unsupported translation to be rejected")
	}
}

func TestClientRejectsWrongBookAndVerseSequence(t *testing.T) {
	tests := []struct {
		name   string
		change func(*chapterResponse)
	}{
		{
			name: "wrong book",
			change: func(response *chapterResponse) {
				response.BookNumber = 19
			},
		},
		{
			name: "wrong chapter",
			change: func(response *chapterResponse) {
				response.Verses[0].Chapter = 3
			},
		},
		{
			name: "non-sequential verses",
			change: func(response *chapterResponse) {
				response.Verses[1].Number = 3
			},
		},
		{
			name: "empty verse",
			change: func(response *chapterResponse) {
				response.Verses[0].Text = "  "
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := validResponse()
			test.change(&response)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(response)
			}))
			defer server.Close()

			client, err := NewClient(server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			ref, _ := domain.NewChapterReference(40, 4, "synodal")
			if _, err := client.FetchChapter(context.Background(), ref); err == nil {
				t.Fatal("expected source validation error")
			}
		})
	}
}

func TestClientDoesNotExposeHTTPErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream private body", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client, err := NewClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := domain.NewChapterReference(40, 4, "synodal")
	_, err = client.FetchChapter(context.Background(), ref)
	if err == nil || strings.Contains(err.Error(), "upstream private body") {
		t.Fatalf("expected safe HTTP error, got %v", err)
	}
}

func TestNewClientRejectsInvalidBaseURL(t *testing.T) {
	if _, err := NewClient("file:///tmp/source", nil); err == nil {
		t.Fatal("expected invalid base URL error")
	}
}
