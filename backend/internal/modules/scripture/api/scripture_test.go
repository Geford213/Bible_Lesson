package api

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

type fakeChapterQuery struct {
	chapter domain.Chapter
	err     error
	got     domain.ChapterReference
}

func (f *fakeChapterQuery) GetChapter(_ context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	f.got = reference
	return f.chapter.Clone(), f.err
}

type fakeTelegraphUseCase struct {
	publishedReference domain.ChapterReference
	cachedReference    domain.ChapterReference
	publishURL         string
	cachedURL          string
	err                error
}

func (f *fakeTelegraphUseCase) PublishChapter(_ context.Context, reference domain.ChapterReference) (string, error) {
	f.publishedReference = reference
	return f.publishURL, f.err
}

func (f *fakeTelegraphUseCase) CachedChapterURL(_ context.Context, reference domain.ChapterReference) (string, error) {
	f.cachedReference = reference
	return f.cachedURL, f.err
}

type fakeTelegraphWorker struct {
	called bool
	err    error
}

func (f *fakeTelegraphWorker) Run(context.Context) error {
	f.called = true
	return f.err
}

func newTestChapter(t *testing.T) domain.Chapter {
	t.Helper()
	reference, err := domain.NewChapterReference(19, 1, "synodal")
	if err != nil {
		t.Fatal(err)
	}
	chapter, err := domain.NewChapter(reference, "Псалтирь", []domain.Verse{
		{Number: 1, Text: "Блажен муж."},
	})
	if err != nil {
		t.Fatal(err)
	}
	return chapter
}

func TestReadChapterMapsStableDTOAndDefaultsTranslation(t *testing.T) {
	chapter := newTestChapter(t)
	reader := &fakeChapterQuery{chapter: chapter}
	scripture := NewScripture(reader, nil, nil)

	got, err := scripture.ReadChapter(context.Background(), ChapterReference{BookID: 19, ChapterNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Reference.TranslationCode != "synodal" || got.BookName != "Псалтирь" {
		t.Fatalf("unexpected public chapter identity: %+v", got)
	}
	if len(got.Verses) != 1 || got.Verses[0].Text != "Блажен муж." {
		t.Fatalf("unexpected public verses: %+v", got.Verses)
	}
	if reader.got.TranslationCode != domain.SynodalTranslationCode || reader.got.BookID != 19 {
		t.Fatalf("unexpected application reference: %+v", reader.got)
	}

	got.Verses[0].Text = "mutated"
	second, err := scripture.ReadChapter(context.Background(), ChapterReference{BookID: 19, ChapterNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	if second.Verses[0].Text != "Блажен муж." {
		t.Fatalf("public DTO leaked mutable application data: %+v", second.Verses)
	}
}

func TestTelegraphCapabilitiesDelegateWithValidatedReference(t *testing.T) {
	publisher := &fakeTelegraphUseCase{
		publishURL: "https://telegra.ph/chapter-page",
		cachedURL:  "https://telegra.ph/cached-page",
	}
	worker := &fakeTelegraphWorker{}
	scripture := NewScripture(nil, publisher, worker)
	reference := ChapterReference{TranslationCode: "syn", BookID: 19, ChapterNumber: 2}

	published, err := scripture.PublishChapterPage(context.Background(), reference)
	if err != nil {
		t.Fatal(err)
	}
	if published != publisher.publishURL || publisher.publishedReference.TranslationCode != domain.SynodalTranslationCode {
		t.Fatalf("unexpected publication result/reference: %q %+v", published, publisher.publishedReference)
	}

	cached, err := scripture.ReadCachedChapterURL(context.Background(), reference)
	if err != nil {
		t.Fatal(err)
	}
	if cached != publisher.cachedURL || publisher.cachedReference.ChapterNumber != 2 {
		t.Fatalf("unexpected cached result/reference: %q %+v", cached, publisher.cachedReference)
	}

	if err := scripture.RunTelegraphWorker(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !worker.called {
		t.Fatal("configured worker was not called")
	}
}

func TestPublicAPIRejectsInvalidReferenceAndMissingCapabilities(t *testing.T) {
	scripture := NewScripture(nil, nil, nil)
	_, err := scripture.ReadChapter(context.Background(), ChapterReference{BookID: 67, ChapterNumber: 1})
	if !errors.Is(err, ErrInvalidReference) {
		t.Fatalf("expected invalid reference error, got %v", err)
	}

	_, err = scripture.ReadChapter(context.Background(), ChapterReference{BookID: 1, ChapterNumber: 1})
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected unconfigured reader error, got %v", err)
	}
	_, err = scripture.PublishChapterPage(context.Background(), ChapterReference{BookID: 1, ChapterNumber: 1})
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected unconfigured publisher error, got %v", err)
	}
	if err := scripture.RunTelegraphWorker(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected unconfigured worker error, got %v", err)
	}
}

func TestPublicAPIRejectsNilContext(t *testing.T) {
	scripture := NewScripture(&fakeChapterQuery{chapter: newTestChapter(t)}, nil, nil)
	if _, err := scripture.ReadChapter(nil, ChapterReference{BookID: 19, ChapterNumber: 1}); err == nil {
		t.Fatal("expected nil context error")
	}
}


func TestPublicAPIMapsModuleNotFoundErrors(t *testing.T) {
	reader := &fakeChapterQuery{err: domain.ErrChapterNotFound}
	scripture := NewScripture(reader, nil, nil)
	_, err := scripture.ReadChapter(context.Background(), ChapterReference{BookID: 1, ChapterNumber: 1})
	if !errors.Is(err, ErrChapterNotFound) {
		t.Fatalf("expected public chapter-not-found error, got %v", err)
	}

	publisher := &fakeTelegraphUseCase{err: domain.ErrTelegraphLinkNotFound}
	scripture = NewScripture(nil, publisher, nil)
	_, err = scripture.ReadCachedChapterURL(context.Background(), ChapterReference{BookID: 1, ChapterNumber: 1})
	if !errors.Is(err, ErrTelegraphLinkNotFound) {
		t.Fatalf("expected public Telegraph-link-not-found error, got %v", err)
	}
}
