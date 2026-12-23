package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

type fakeTelegraphLinks struct {
	mu      sync.Mutex
	links   map[string]domain.TelegraphLink
	getErr  error
	saveErr error
	saves   int
}

func newFakeTelegraphLinks() *fakeTelegraphLinks {
	return &fakeTelegraphLinks{links: make(map[string]domain.TelegraphLink)}
}

func telegraphLinkKey(reference domain.ChapterReference, checksum domain.TelegraphContentChecksum) string {
	return fmt.Sprintf("%s:%d:%d:%s", reference.TranslationCode, reference.BookID, reference.ChapterNumber, checksum)
}

func (s *fakeTelegraphLinks) GetTelegraphLink(
	_ context.Context,
	reference domain.ChapterReference,
	checksum domain.TelegraphContentChecksum,
) (domain.TelegraphLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return domain.TelegraphLink{}, s.getErr
	}
	link, ok := s.links[telegraphLinkKey(reference, checksum)]
	if !ok {
		return domain.TelegraphLink{}, domain.ErrTelegraphLinkNotFound
	}
	return link, nil
}

func (s *fakeTelegraphLinks) SaveTelegraphLink(_ context.Context, link domain.TelegraphLink) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.saves++
	key := telegraphLinkKey(link.Reference, link.PageContentChecksum)
	if _, exists := s.links[key]; !exists {
		s.links[key] = link
	}
	return nil
}

type fakeTelegraphPages struct {
	mu    sync.Mutex
	url   string
	err   error
	calls int
	title string
	body  []byte
}

func (p *fakeTelegraphPages) CreatePage(_ context.Context, title string, body []byte) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.title = title
	p.body = append([]byte(nil), body...)
	return p.url, p.err
}

func (p *fakeTelegraphPages) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func TestChapterPublisherCreatesPageAndReusesPersistentLink(t *testing.T) {
	reference := testReference(t)
	chapter := testChapter(t, reference, "midvash", "synodal")
	chapter.ContentChecksum = chapterContentChecksum(chapter)
	store := newFakeStore()
	store.chapters[reference] = chapter
	links := newFakeTelegraphLinks()
	pages := &fakeTelegraphPages{url: "https://telegra.ph/John-3-01-01"}
	publisher := NewChapterPublisher(store, links, pages)

	first, err := publisher.PublishChapter(context.Background(), reference)
	if err != nil {
		t.Fatalf("first PublishChapter: %v", err)
	}
	second, err := publisher.PublishChapter(context.Background(), reference)
	if err != nil {
		t.Fatalf("second PublishChapter: %v", err)
	}
	cached, err := publisher.CachedChapterURL(context.Background(), reference)
	if err != nil {
		t.Fatalf("CachedChapterURL: %v", err)
	}
	if first != pages.url || second != first || cached != first {
		t.Fatalf("first=%q second=%q cached=%q", first, second, cached)
	}
	if pages.callCount() != 1 {
		t.Fatalf("Telegraph API called %d times, want one", pages.callCount())
	}
	if links.saves != 1 {
		t.Fatalf("Telegraph links saved %d times, want one", links.saves)
	}
	if pages.title != "Иоанна — глава 3" {
		t.Fatalf("page title = %q", pages.title)
	}
	if !strings.Contains(string(pages.body), "1. В начале") || !strings.Contains(string(pages.body), "2. Оно было") {
		t.Fatalf("serialized page omitted verse text: %s", pages.body)
	}
}

func TestChapterPublisherRequiresPersistedExternalChapter(t *testing.T) {
	reference := testReference(t)
	offline, err := domain.NewChapter(reference, "Иоанна", []domain.Verse{{Number: 1, Text: "Офлайн стих."}})
	if err != nil {
		t.Fatal(err)
	}
	store := newFakeStore()
	store.chapters[reference] = offline
	pages := &fakeTelegraphPages{url: "https://telegra.ph/John-3-01-01"}
	publisher := NewChapterPublisher(store, newFakeTelegraphLinks(), pages)

	_, err = publisher.PublishChapter(context.Background(), reference)
	if !errors.Is(err, domain.ErrInvalidChapter) {
		t.Fatalf("expected offline chapter to be rejected, got %v", err)
	}
	if pages.callCount() != 0 {
		t.Fatal("Telegraph API called for an offline chapter")
	}
}

func TestChapterPublisherPropagatesLinkStoreFailure(t *testing.T) {
	reference := testReference(t)
	chapter := testChapter(t, reference, "midvash", "synodal")
	chapter.ContentChecksum = chapterContentChecksum(chapter)
	store := newFakeStore()
	store.chapters[reference] = chapter
	links := newFakeTelegraphLinks()
	links.getErr = errors.New("database read unavailable")
	pages := &fakeTelegraphPages{url: "https://telegra.ph/John-3-01-01"}

	_, err := NewChapterPublisher(store, links, pages).PublishChapter(context.Background(), reference)
	if err == nil || !strings.Contains(err.Error(), "database read unavailable") {
		t.Fatalf("expected link read error, got %v", err)
	}
	if pages.callCount() != 0 {
		t.Fatal("Telegraph page created after link store failure")
	}
}

func TestChapterPublisherRejectsInvalidPageURL(t *testing.T) {
	reference := testReference(t)
	chapter := testChapter(t, reference, "midvash", "synodal")
	chapter.ContentChecksum = chapterContentChecksum(chapter)
	store := newFakeStore()
	store.chapters[reference] = chapter
	pages := &fakeTelegraphPages{url: "https://example.com/not-telegraph"}

	_, err := NewChapterPublisher(store, newFakeTelegraphLinks(), pages).PublishChapter(context.Background(), reference)
	if !errors.Is(err, domain.ErrInvalidTelegraphLink) {
		t.Fatalf("expected ErrInvalidTelegraphLink, got %v", err)
	}
}

func TestBuildTelegraphPageEnforcesContentLimit(t *testing.T) {
	reference := testReference(t)
	chapter, err := domain.NewChapter(reference, "Иоанна", []domain.Verse{{
		Number: 1,
		Text:   strings.Repeat("слово ", maxTelegraphContentBytes),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := buildTelegraphPage(chapter); err == nil {
		t.Fatal("expected oversize Telegraph content to be rejected")
	}
}

func TestChapterPublisherReturnsCanonicalLinkAfterSaveRace(t *testing.T) {
	reference := testReference(t)
	chapter := testChapter(t, reference, "midvash", "synodal")
	chapter.ContentChecksum = chapterContentChecksum(chapter)
	store := newFakeStore()
	store.chapters[reference] = chapter
	links := newFakeTelegraphLinks()
	pages := &fakeTelegraphPages{url: "https://telegra.ph/created-by-this-worker"}
	publisher := NewChapterPublisher(store, links, pages)

	// Simulate a competing worker that inserted a different canonical URL first.
	linksAfterRace := &canonicalRaceLinks{fakeTelegraphLinks: links, canonicalURL: "https://graph.org/canonical-page"}
	got, err := NewChapterPublisher(store, linksAfterRace, pages).PublishChapter(context.Background(), reference)
	if err != nil {
		t.Fatalf("PublishChapter after insert race: %v", err)
	}
	if got != linksAfterRace.canonicalURL {
		t.Fatalf("returned URL = %q, want canonical URL %q", got, linksAfterRace.canonicalURL)
	}
}

type canonicalRaceLinks struct {
	*fakeTelegraphLinks
	canonicalURL string
}

func (s *canonicalRaceLinks) GetTelegraphLink(
	ctx context.Context,
	reference domain.ChapterReference,
	checksum domain.TelegraphContentChecksum,
) (domain.TelegraphLink, error) {
	link, err := s.fakeTelegraphLinks.GetTelegraphLink(ctx, reference, checksum)
	if err != nil {
		return domain.TelegraphLink{}, err
	}
	link.PageURL = s.canonicalURL
	return link, nil
}

func TestChapterPublisherChecksCancellationThroughDependencies(t *testing.T) {
	reference := testReference(t)
	chapter := testChapter(t, reference, "midvash", "synodal")
	store := newFakeStore()
	store.chapters[reference] = chapter
	pages := &fakeTelegraphPages{err: context.Canceled}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := NewChapterPublisher(store, newFakeTelegraphLinks(), pages).PublishChapter(ctx, reference)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
