package offline

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

func TestEmbeddedSourceLoadsSynodalChapterWithoutExternalMetadata(t *testing.T) {
	files := fstest.MapFS{
		"chapters/synodal/43/3.json": &fstest.MapFile{Data: []byte(`{
			"book":"Иоанна",
			"chapter":3,
			"translation":"Синодальный перевод",
			"verses":[
				{"number":1,"text":"Первый стих."},
				{"number":2,"text":"Второй стих."}
			]
		}`)},
	}
	source := NewEmbeddedSourceWithFS(files)
	ref, _ := domain.NewChapterReference(43, 3, "synodal")
	chapter, err := source.LoadChapter(context.Background(), ref)
	if err != nil {
		t.Fatalf("LoadChapter: %v", err)
	}
	if chapter.BookName != "Иоанна" || chapter.Reference != ref || len(chapter.Verses) != 2 {
		t.Fatalf("unexpected offline chapter: %+v", chapter)
	}
	if chapter.Source.Provider != "" || chapter.Source.Version != "" || !chapter.FetchedAt.IsZero() {
		t.Fatalf("offline chapter unexpectedly contains external source metadata: %+v", chapter)
	}
}

func TestEmbeddedSourceReturnsNotFoundForMissingChapter(t *testing.T) {
	source := NewEmbeddedSourceWithFS(fstest.MapFS{})
	ref, _ := domain.NewChapterReference(43, 3, "synodal")
	_, err := source.LoadChapter(context.Background(), ref)
	if !errors.Is(err, domain.ErrChapterNotFound) {
		t.Fatalf("expected ErrChapterNotFound, got %v", err)
	}
}

func TestEmbeddedSourceRejectsInvalidOfflineFile(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{
			name: "wrong translation",
			data: `{"book":"Иоанна","chapter":3,"translation":"KJV","verses":[{"number":1,"text":"Text"}]}`,
		},
		{
			name: "wrong chapter",
			data: `{"book":"Иоанна","chapter":4,"translation":"synodal","verses":[{"number":1,"text":"Text"}]}`,
		},
		{
			name: "non-sequential verses",
			data: `{"book":"Иоанна","chapter":3,"translation":"synodal","verses":[{"number":2,"text":"Text"}]}`,
		},
		{
			name: "empty verse",
			data: `{"book":"Иоанна","chapter":3,"translation":"synodal","verses":[{"number":1,"text":"  "}]}`,
		},
		{
			name: "invalid JSON",
			data: `{"book":`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			files := fstest.MapFS{
				"chapters/synodal/43/3.json": &fstest.MapFile{Data: []byte(test.data)},
			}
			source := NewEmbeddedSourceWithFS(files)
			ref, _ := domain.NewChapterReference(43, 3, "synodal")
			if _, err := source.LoadChapter(context.Background(), ref); !errors.Is(err, domain.ErrInvalidChapter) {
				t.Fatalf("expected ErrInvalidChapter, got %v", err)
			}
		})
	}
}

func TestEmbeddedSourceHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := NewEmbeddedSourceWithFS(fstest.MapFS{})
	ref, _ := domain.NewChapterReference(43, 3, "synodal")
	if _, err := source.LoadChapter(ctx, ref); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
