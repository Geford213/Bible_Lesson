package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

type fakeStore struct {
	mu       sync.Mutex
	chapters map[domain.ChapterReference]domain.Chapter
	getErr   error
	saveErr  error
	saves    int
}

func newFakeStore() *fakeStore {
	return &fakeStore{chapters: make(map[domain.ChapterReference]domain.Chapter)}
}

func (s *fakeStore) GetChapter(_ context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return domain.Chapter{}, s.getErr
	}
	chapter, ok := s.chapters[reference]
	if !ok {
		return domain.Chapter{}, domain.ErrChapterNotFound
	}
	return chapter.Clone(), nil
}

func (s *fakeStore) SaveChapter(_ context.Context, chapter domain.Chapter) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.saves++
	s.chapters[chapter.Reference] = chapter.Clone()
	return nil
}

func (s *fakeStore) snapshot() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.chapters), s.saves
}

type fakeSource struct {
	calls   atomic.Int32
	chapter domain.Chapter
	err     error
	delay   time.Duration
}

func (s *fakeSource) FetchChapter(ctx context.Context, _ domain.ChapterReference) (domain.Chapter, error) {
	s.calls.Add(1)
	if s.delay > 0 {
		timer := time.NewTimer(s.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return domain.Chapter{}, ctx.Err()
		case <-timer.C:
		}
	}
	return s.chapter.Clone(), s.err
}

type fakeOfflineSource struct {
	calls   atomic.Int32
	chapter domain.Chapter
	err     error
}

func (s *fakeOfflineSource) LoadChapter(_ context.Context, _ domain.ChapterReference) (domain.Chapter, error) {
	s.calls.Add(1)
	return s.chapter.Clone(), s.err
}

func testReference(t *testing.T) domain.ChapterReference {
	t.Helper()
	reference, err := domain.NewChapterReference(43, 3, "synodal")
	if err != nil {
		t.Fatal(err)
	}
	return reference
}

func testChapter(t *testing.T, reference domain.ChapterReference, provider, version string) domain.Chapter {
	t.Helper()
	chapter, err := domain.NewChapter(reference, "Иоанна", []domain.Verse{
		{Number: 1, Text: "В начале было Сло́во."},
		{Number: 2, Text: "Оно было у Бога."},
	})
	if err != nil {
		t.Fatal(err)
	}
	chapter.Source = domain.SourceMetadata{Provider: provider, Version: version}
	chapter.FetchedAt = time.Now().UTC()
	return chapter
}

func TestChapterServiceReturnsStoredChapterWithoutCallingSources(t *testing.T) {
	reference := testReference(t)
	stored := testChapter(t, reference, "midvash", "synodal")
	stored.ContentChecksum = chapterContentChecksum(stored)
	store := newFakeStore()
	store.chapters[reference] = stored
	primary := &fakeSource{}
	secondary := &fakeSource{}

	service := NewChapterService(store, primary, secondary, nil, nil)
	got, err := service.GetChapter(context.Background(), reference)
	if err != nil {
		t.Fatalf("GetChapter: %v", err)
	}
	if got.BookName != stored.BookName || got.ContentChecksum != stored.ContentChecksum {
		t.Fatalf("unexpected stored chapter: %+v", got)
	}
	if primary.calls.Load() != 0 || secondary.calls.Load() != 0 {
		t.Fatal("external sources were called despite a stored chapter")
	}
}

func TestChapterServiceFetchesPrimaryAndPersistsChecksum(t *testing.T) {
	reference := testReference(t)
	primaryChapter := testChapter(t, reference, "midvash", "synodal")
	primary := &fakeSource{chapter: primaryChapter}
	secondary := &fakeSource{}
	store := newFakeStore()

	service := NewChapterService(store, primary, secondary, nil, nil)
	got, err := service.GetChapter(context.Background(), reference)
	if err != nil {
		t.Fatalf("GetChapter: %v", err)
	}
	count, saves := store.snapshot()
	if count != 1 || saves != 1 {
		t.Fatalf("stored chapters=%d saves=%d, want 1/1", count, saves)
	}
	if got.ContentChecksum == "" || got.ContentChecksum != chapterContentChecksum(primaryChapter) {
		t.Fatalf("unexpected checksum: %q", got.ContentChecksum)
	}
	if secondary.calls.Load() != 0 {
		t.Fatal("fallback source was called after primary succeeded")
	}
}

func TestChapterServiceUsesGetBibleAfterMidvashFailure(t *testing.T) {
	reference := testReference(t)
	primary := &fakeSource{err: errors.New("primary is unavailable")}
	secondary := &fakeSource{chapter: testChapter(t, reference, "getbible", "Synodal Translation (1876)")}
	store := newFakeStore()

	service := NewChapterService(store, primary, secondary, nil, nil)
	chapter, err := service.GetChapter(context.Background(), reference)
	if err != nil {
		t.Fatalf("GetChapter: %v", err)
	}
	if chapter.Source.Provider != "getbible" {
		t.Fatalf("provider=%q, want getbible", chapter.Source.Provider)
	}
	if primary.calls.Load() != 1 || secondary.calls.Load() != 1 {
		t.Fatalf("source calls primary=%d secondary=%d", primary.calls.Load(), secondary.calls.Load())
	}
}

func TestChapterServiceUsesOfflineCopyWithoutPersistingIt(t *testing.T) {
	reference := testReference(t)
	primary := &fakeSource{err: errors.New("primary down")}
	secondary := &fakeSource{err: errors.New("secondary down")}
	offlineChapter, _ := domain.NewChapter(reference, "Иоанна", []domain.Verse{{Number: 1, Text: "Локальный стих."}})
	offline := &fakeOfflineSource{chapter: offlineChapter}
	store := newFakeStore()

	service := NewChapterService(store, primary, secondary, offline, nil)
	got, err := service.GetChapter(context.Background(), reference)
	if err != nil {
		t.Fatalf("GetChapter: %v", err)
	}
	count, saves := store.snapshot()
	if count != 0 || saves != 0 {
		t.Fatalf("offline chapter was persisted: count=%d saves=%d", count, saves)
	}
	if got.BookName != "Иоанна" || got.Source.Provider != "" {
		t.Fatalf("unexpected offline chapter: %+v", got)
	}
}

func TestChapterServiceReturnsUnavailableWhenAllSourcesFail(t *testing.T) {
	reference := testReference(t)
	primary := &fakeSource{err: errors.New("primary down")}
	secondary := &fakeSource{err: errors.New("secondary down")}
	offline := &fakeOfflineSource{err: domain.ErrChapterNotFound}
	service := NewChapterService(newFakeStore(), primary, secondary, offline, nil)

	_, err := service.GetChapter(context.Background(), reference)
	if !errors.Is(err, ErrChapterUnavailable) {
		t.Fatalf("expected ErrChapterUnavailable, got %v", err)
	}
}

func TestChapterServiceDoesNotFetchWhenPostgresFails(t *testing.T) {
	reference := testReference(t)
	store := newFakeStore()
	store.getErr = errors.New("database unavailable")
	primary := &fakeSource{chapter: testChapter(t, reference, "midvash", "synodal")}
	service := NewChapterService(store, primary, nil, nil, nil)

	_, err := service.GetChapter(context.Background(), reference)
	if err == nil || !strings.Contains(err.Error(), "database unavailable") {
		t.Fatalf("expected database error, got %v", err)
	}
	if primary.calls.Load() != 0 {
		t.Fatal("external source called after a database failure")
	}
}

func TestChapterServiceDeduplicatesConcurrentLoads(t *testing.T) {
	reference := testReference(t)
	primary := &fakeSource{
		chapter: testChapter(t, reference, "midvash", "synodal"),
		delay:   50 * time.Millisecond,
	}
	service := NewChapterService(newFakeStore(), primary, nil, nil, nil)

	const callers = 8
	var workers sync.WaitGroup
	errorsFound := make(chan error, callers)
	for range callers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			_, err := service.GetChapter(context.Background(), reference)
			errorsFound <- err
		}()
	}
	workers.Wait()
	close(errorsFound)
	for err := range errorsFound {
		if err != nil {
			t.Errorf("GetChapter: %v", err)
		}
	}
	if calls := primary.calls.Load(); calls != 1 {
		t.Fatalf("primary source called %d times, want 1", calls)
	}
}

func TestChapterServiceRejectsMismatchedSourceMetadata(t *testing.T) {
	reference := testReference(t)
	primary := &fakeSource{
		chapter: testChapter(t, reference, "getbible", "Synodal Translation (1876)"),
	}
	offline := &fakeOfflineSource{err: fmt.Errorf("offline unavailable")}
	service := NewChapterService(newFakeStore(), primary, nil, offline, nil)

	_, err := service.GetChapter(context.Background(), reference)
	if !errors.Is(err, ErrChapterUnavailable) {
		t.Fatalf("expected unavailable error after rejecting the mismatched primary, got %v", err)
	}
}
