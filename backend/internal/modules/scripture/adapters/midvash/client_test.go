package midvash

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

func testCatalog() booksResponse {
	response := booksResponse{}
	response.Meta.Total = domain.LastBookID
	for id := domain.FirstBookID; id <= domain.LastBookID; id++ {
		item := book{ID: id}
		item.Slug.English = "book-" + strconv.Itoa(id)
		item.Name.English = "Book " + strconv.Itoa(id)
		item.Name.Russian = "Книга " + strconv.Itoa(id)
		if id == 40 {
			item.Slug.English = "matthew"
			item.Name.English = "Matthew"
			item.Name.Russian = "Матфей"
		}
		response.Data = append(response.Data, item)
	}
	return response
}

func TestClientFetchChapterAndCachesCatalog(t *testing.T) {
	catalog := testCatalog()
	var catalogRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/books":
			catalogRequests.Add(1)
			_ = json.NewEncoder(w).Encode(catalog)
		case "/v1/synodal/matthew/4":
			response := chapterResponse{}
			response.Data.Version = "synodal"
			response.Data.Book = "matthew"
			response.Data.BookName = "Matthew"
			response.Data.Chapter = 4
			response.Data.Verse = 1
			response.Data.VerseEnd = 2
			response.Data.Verses = []string{"Первый стих.", "Второй стих."}
			response.Meta.Total = 2
			response.Meta.Copyright = "Public Domain"
			_ = json.NewEncoder(w).Encode(response)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := domain.NewChapterReference(40, 4, "synodal")
	for range 2 {
		chapter, err := client.FetchChapter(context.Background(), ref)
		if err != nil {
			t.Fatalf("FetchChapter: %v", err)
		}
		if chapter.BookName != "Матфей" || chapter.Reference.ChapterNumber != 4 ||
			chapter.Source.Provider != "midvash" || chapter.Source.Version != "synodal" {
			t.Fatalf("unexpected chapter: %+v", chapter)
		}
		if len(chapter.Verses) != 2 || chapter.Verses[1].Number != 2 || chapter.Verses[1].Text != "Второй стих." {
			t.Fatalf("unexpected verses: %+v", chapter.Verses)
		}
		if chapter.Source.Copyright == nil || *chapter.Source.Copyright != "Public Domain" {
			t.Fatalf("copyright metadata was not preserved: %+v", chapter.Source)
		}
	}
	if got := catalogRequests.Load(); got != 1 {
		t.Fatalf("catalog requested %d times, want 1", got)
	}
}

func TestClientRejectsDifferentTranslationAndIncompleteChapter(t *testing.T) {
	catalog := testCatalog()
	tests := []struct {
		name      string
		version   string
		verseEnd  int
		verses    []string
		metaTotal int
	}{
		{name: "different translation", version: "kjv", verseEnd: 1, verses: []string{"Text"}, metaTotal: 1},
		{name: "incomplete range", version: "synodal", verseEnd: 2, verses: []string{"Один стих."}, metaTotal: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/books" {
					_ = json.NewEncoder(w).Encode(catalog)
					return
				}
				response := chapterResponse{}
				response.Data.Version = test.version
				response.Data.Book = "matthew"
				response.Data.BookName = "Matthew"
				response.Data.Chapter = 4
				response.Data.Verse = 1
				response.Data.VerseEnd = test.verseEnd
				response.Data.Verses = test.verses
				response.Meta.Total = test.metaTotal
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

func TestClientRejectsInvalidCatalog(t *testing.T) {
	catalog := testCatalog()
	catalog.Data[1].ID = catalog.Data[0].ID
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(catalog)
	}))
	defer server.Close()

	client, err := NewClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := domain.NewChapterReference(40, 4, "synodal")
	if _, err := client.FetchChapter(context.Background(), ref); err == nil {
		t.Fatal("expected invalid catalog to be rejected")
	}
}

func TestClientRejectsUnsafeSlug(t *testing.T) {
	catalog := testCatalog()
	catalog.Data[39].Slug.English = "../matthew"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(catalog)
	}))
	defer server.Close()

	client, err := NewClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := domain.NewChapterReference(40, 4, "synodal")
	if _, err := client.FetchChapter(context.Background(), ref); err == nil {
		t.Fatal("expected unsafe slug to be rejected")
	}
}
