package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrChapterUnavailable = errors.New("полная глава Библии временно недоступна")
	ErrServiceUnavailable = errors.New("Scripture chapter service is not configured")
)

type sourceCandidate struct {
	name    string
	version string
	source  ports.ChapterSource
}

type chapterFlight struct {
	done    chan struct{}
	chapter domain.Chapter
	err     error
}

// ChapterService coordinates chapter reads, ordered source fallback, persistence,
// and optional offline recovery. It depends only on Scripture ports and the domain.
type ChapterService struct {
	store   ports.ChapterStore
	sources []sourceCandidate
	offline ports.OfflineChapterSource
	logger  *slog.Logger

	flightMu sync.Mutex
	flights  map[domain.ChapterReference]*chapterFlight
}

// NewChapterService creates a retrieval service with a fixed source priority:
// Midvash first, then GetBible. Sources are intentionally not raced in parallel
// because equivalence between provider editions has not been established.
func NewChapterService(
	store ports.ChapterStore,
	primary ports.ChapterSource,
	secondary ports.ChapterSource,
	offline ports.OfflineChapterSource,
	logger *slog.Logger,
) *ChapterService {
	if logger == nil {
		logger = slog.Default()
	}
	return &ChapterService{
		store: store,
		sources: []sourceCandidate{
			{name: "midvash", version: "synodal", source: primary},
			{name: "getbible", version: "Synodal Translation (1876)", source: secondary},
		},
		offline: offline,
		logger:  logger,
		flights: make(map[domain.ChapterReference]*chapterFlight),
	}
}

// GetChapter returns the stored chapter when available. Otherwise it fetches
// from Midvash, falls back to GetBible, then tries an embedded offline copy.
// Concurrent requests for the same reference share one fetch operation.
func (s *ChapterService) GetChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	if ctx == nil {
		return domain.Chapter{}, fmt.Errorf("get Scripture chapter: nil context")
	}
	if s == nil || s.store == nil {
		return domain.Chapter{}, ErrServiceUnavailable
	}
	if err := reference.Validate(); err != nil {
		return domain.Chapter{}, err
	}

	stored, err := s.loadStoredChapter(ctx, reference)
	if err == nil {
		return stored.Clone(), nil
	}
	if !errors.Is(err, domain.ErrChapterNotFound) {
		return domain.Chapter{}, fmt.Errorf("read Scripture chapter from PostgreSQL: %w", err)
	}

	flight, leader := s.joinFlight(reference)
	if !leader {
		select {
		case <-ctx.Done():
			return domain.Chapter{}, ctx.Err()
		case <-flight.done:
			return flight.chapter.Clone(), flight.err
		}
	}

	chapter, loadErr := s.loadOrFetchChapter(ctx, reference)
	s.finishFlight(reference, flight, chapter, loadErr)
	return chapter.Clone(), loadErr
}

func (s *ChapterService) loadStoredChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	stored, err := s.store.GetChapter(ctx, reference)
	if err != nil {
		return domain.Chapter{}, err
	}
	if stored.Reference != reference {
		return domain.Chapter{}, fmt.Errorf("%w: stored chapter reference does not match request", domain.ErrInvalidChapter)
	}
	if err := stored.Validate(); err != nil {
		return domain.Chapter{}, fmt.Errorf("%w: stored chapter is invalid: %v", domain.ErrInvalidChapter, err)
	}
	if err := stored.ContentChecksum.Validate(); err != nil {
		return domain.Chapter{}, fmt.Errorf("%w: stored chapter checksum is invalid: %v", domain.ErrInvalidChapter, err)
	}
	return stored, nil
}

func (s *ChapterService) loadOrFetchChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	// A second read closes the race between the initial SELECT and joining the flight.
	stored, err := s.loadStoredChapter(ctx, reference)
	if err == nil {
		return stored, nil
	}
	if !errors.Is(err, domain.ErrChapterNotFound) {
		return domain.Chapter{}, fmt.Errorf("re-read Scripture chapter from PostgreSQL: %w", err)
	}

	var lastSourceError error
	for index, candidate := range s.sources {
		if candidate.source == nil {
			continue
		}
		chapter, fetchErr := candidate.source.FetchChapter(ctx, reference)
		if fetchErr == nil {
			fetchErr = validateExternalChapter(chapter, reference, candidate)
		}
		if fetchErr != nil {
			lastSourceError = fetchErr
			s.logger.Warn("failed to fetch Scripture chapter from source",
				"provider", candidate.name,
				"book_id", reference.BookID,
				"chapter", reference.ChapterNumber,
				"reason", fetchErr.Error(),
			)
			if ctx.Err() != nil {
				return domain.Chapter{}, ctx.Err()
			}
			continue
		}

		chapter.ContentChecksum = chapterContentChecksum(chapter)
		if chapter.FetchedAt.IsZero() {
			chapter.FetchedAt = time.Now().UTC()
		} else {
			chapter.FetchedAt = chapter.FetchedAt.UTC()
		}
		if err := chapter.Validate(); err != nil {
			return domain.Chapter{}, fmt.Errorf("validate fetched Scripture chapter: %w", err)
		}
		if err := s.store.SaveChapter(ctx, chapter); err != nil {
			return domain.Chapter{}, fmt.Errorf("save fetched Scripture chapter in PostgreSQL: %w", err)
		}
		if index > 0 {
			s.logger.Info("Scripture chapter fetched from fallback source",
				"provider", candidate.name,
				"book_id", reference.BookID,
				"chapter", reference.ChapterNumber,
			)
		}
		return chapter, nil
	}

	if err := ctx.Err(); err != nil {
		return domain.Chapter{}, err
	}
	if s.offline != nil {
		offlineChapter, offlineErr := s.offline.LoadChapter(ctx, reference)
		if offlineErr == nil {
			if offlineChapter.Reference != reference {
				offlineErr = fmt.Errorf("%w: offline reference does not match request", domain.ErrInvalidChapter)
			} else if err := offlineChapter.Validate(); err != nil {
				offlineErr = err
			} else if strings.TrimSpace(offlineChapter.Source.Provider) != "" || strings.TrimSpace(offlineChapter.Source.Version) != "" {
				offlineErr = fmt.Errorf("%w: offline chapter must not claim external source metadata", domain.ErrInvalidChapter)
			} else {
				s.logger.Warn("Scripture chapter returned from embedded offline copy",
					"book_id", reference.BookID,
					"chapter", reference.ChapterNumber,
				)
				return offlineChapter, nil
			}
		}
		s.logger.Error("Scripture chapter is unavailable from remote and offline sources",
			"book_id", reference.BookID,
			"chapter", reference.ChapterNumber,
			"remote_reason", safeErrorText(lastSourceError),
			"offline_reason", safeErrorText(offlineErr),
		)
	} else {
		s.logger.Error("Scripture chapter is unavailable from remote sources",
			"book_id", reference.BookID,
			"chapter", reference.ChapterNumber,
			"remote_reason", safeErrorText(lastSourceError),
		)
	}
	return domain.Chapter{}, fmt.Errorf("%w: book %d, chapter %d", ErrChapterUnavailable, reference.BookID, reference.ChapterNumber)
}

func validateExternalChapter(chapter domain.Chapter, reference domain.ChapterReference, candidate sourceCandidate) error {
	if chapter.Reference != reference {
		return fmt.Errorf("%w: provider returned a different chapter reference", domain.ErrInvalidChapter)
	}
	if err := chapter.Validate(); err != nil {
		return fmt.Errorf("%w: provider returned an invalid chapter: %v", domain.ErrInvalidChapter, err)
	}
	if chapter.Source.Provider != candidate.name || chapter.Source.Version != candidate.version {
		return fmt.Errorf("%w: provider metadata does not match expected %s/%s", domain.ErrInvalidChapter, candidate.name, candidate.version)
	}
	return nil
}

// chapterContentChecksum preserves the existing checksum contract: NFC-normalize
// each verse, collapse whitespace within it, join verse text with one space, then
// hash the resulting UTF-8 bytes.
func chapterContentChecksum(chapter domain.Chapter) domain.ContentChecksum {
	var normalized strings.Builder
	for _, verse := range chapter.Verses {
		text := norm.NFC.String(verse.Text)
		text = strings.Join(strings.Fields(text), " ")
		if normalized.Len() > 0 {
			normalized.WriteByte(' ')
		}
		normalized.WriteString(text)
	}
	return domain.NewContentChecksum([]byte(strings.TrimSpace(normalized.String())))
}

func safeErrorText(err error) string {
	if err == nil {
		return "no error details"
	}
	return err.Error()
}

func (s *ChapterService) joinFlight(reference domain.ChapterReference) (*chapterFlight, bool) {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()
	if flight, exists := s.flights[reference]; exists {
		return flight, false
	}
	flight := &chapterFlight{done: make(chan struct{})}
	s.flights[reference] = flight
	return flight, true
}

func (s *ChapterService) finishFlight(reference domain.ChapterReference, flight *chapterFlight, chapter domain.Chapter, err error) {
	s.flightMu.Lock()
	flight.chapter = chapter.Clone()
	flight.err = err
	delete(s.flights, reference)
	close(flight.done)
	s.flightMu.Unlock()
}
