// Package api exposes Scripture contracts without leaking domain, port or adapter types.
package api

import (
	"context"
	"errors"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

var (
	ErrNotConfigured         = errors.New("scripture API capability is not configured")
	ErrInvalidReference      = errors.New("invalid Scripture chapter reference")
	ErrChapterNotFound       = errors.New("Scripture chapter not found")
	ErrTelegraphLinkNotFound = errors.New("Scripture Telegraph link not found")
)

// ChapterReference identifies one chapter in a supported translation.
// An empty TranslationCode keeps the historical default of the Synodal translation.
type ChapterReference struct {
	TranslationCode string `json:"translation_code,omitempty"`
	BookID          int    `json:"book_id"`
	ChapterNumber   int    `json:"chapter_number"`
}

// Validate reports whether the reference belongs to the supported Scripture catalog.
func (reference ChapterReference) Validate() error {
	_, err := reference.toDomain()
	return err
}

func (reference ChapterReference) toDomain() (domain.ChapterReference, error) {
	parsed, err := domain.NewChapterReference(reference.BookID, reference.ChapterNumber, reference.TranslationCode)
	if err != nil {
		return domain.ChapterReference{}, ErrInvalidReference
	}
	return parsed, nil
}

func referenceFromDomain(reference domain.ChapterReference) ChapterReference {
	return ChapterReference{
		TranslationCode: reference.TranslationCode.String(),
		BookID:          int(reference.BookID),
		ChapterNumber:   reference.ChapterNumber,
	}
}

// Verse is a transport-neutral verse in the public Scripture contract.
type Verse struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

// SourceMetadata describes the provider that supplied a persisted chapter.
// Offline fallback chapters may have empty provider metadata.
type SourceMetadata struct {
	Provider  string  `json:"provider,omitempty"`
	Version   string  `json:"version,omitempty"`
	Copyright *string `json:"copyright,omitempty"`
}

// Chapter is a stable read model. It deliberately contains no persistence or
// provider-specific implementation types.
type Chapter struct {
	Reference       ChapterReference `json:"reference"`
	BookName        string           `json:"book_name"`
	Verses          []Verse          `json:"verses"`
	Source          SourceMetadata   `json:"source"`
	ContentChecksum string           `json:"content_checksum,omitempty"`
	FetchedAt       time.Time        `json:"fetched_at,omitempty"`
	CreatedAt       time.Time        `json:"created_at,omitempty"`
	UpdatedAt       time.Time        `json:"updated_at,omitempty"`
}

// ChapterReader is the public read contract for other modules and inbound adapters.
type ChapterReader interface {
	ReadChapter(context.Context, ChapterReference) (Chapter, error)
}

// ChapterPagePublisher publishes a chapter and returns its canonical Telegraph URL.
type ChapterPagePublisher interface {
	PublishChapterPage(context.Context, ChapterReference) (string, error)
}

// CachedChapterLinkReader reads a prepared page URL without contacting Telegraph.
type CachedChapterLinkReader interface {
	ReadCachedChapterURL(context.Context, ChapterReference) (string, error)
}

// TelegraphWorker is the public lifecycle contract for the chapter publication worker.
type TelegraphWorker interface {
	RunTelegraphWorker(context.Context) error
}

// ChapterProvider is the API-owned input contract for chapter reads. Adapters
// translate its DTOs to the module's Domain without exposing Domain types here.
type ChapterProvider interface {
	GetChapter(context.Context, ChapterReference) (Chapter, error)
}

// TelegraphProvider supplies publication and cache lookups through API-owned
// chapter references. Its implementation belongs to an inbound adapter or the
// Composition Root.
type TelegraphProvider interface {
	PublishChapter(context.Context, ChapterReference) (string, error)
	CachedChapterURL(context.Context, ChapterReference) (string, error)
}

// TelegraphWorkerRunner is the lifecycle contract for the background worker.
type TelegraphWorkerRunner interface {
	Run(context.Context) error
}

// Scripture is a small public facade over the module's application use cases.
// Its constructor accepts API-owned provider contracts; consumers never need to
// import the module's Domain, Ports or Adapters.
type Scripture struct {
	chapters  ChapterProvider
	telegraph TelegraphProvider
	worker    TelegraphWorkerRunner
}

// NewScripture builds the public facade. Capabilities may be nil when an
// application does not enable chapter reads or Telegraph publication.
func NewScripture(chapters ChapterProvider, telegraph TelegraphProvider, worker TelegraphWorkerRunner) *Scripture {
	return &Scripture{chapters: chapters, telegraph: telegraph, worker: worker}
}

// ReadChapter returns the chapter read model for a validated public reference.
func (s *Scripture) ReadChapter(ctx context.Context, reference ChapterReference) (Chapter, error) {
	if ctx == nil {
		return Chapter{}, errors.New("scripture API context is nil")
	}
	domainReference, err := reference.toDomain()
	if err != nil {
		return Chapter{}, err
	}
	if s == nil || s.chapters == nil {
		return Chapter{}, ErrNotConfigured
	}
	normalizedReference := referenceFromDomain(domainReference)
	chapter, err := s.chapters.GetChapter(ctx, normalizedReference)
	if err != nil {
		return Chapter{}, publicError(err)
	}
	return cloneChapter(chapter), nil
}

// PublishChapterPage delegates page creation to the application use case.
func (s *Scripture) PublishChapterPage(ctx context.Context, reference ChapterReference) (string, error) {
	if ctx == nil {
		return "", errors.New("scripture API context is nil")
	}
	domainReference, err := reference.toDomain()
	if err != nil {
		return "", err
	}
	if s == nil || s.telegraph == nil {
		return "", ErrNotConfigured
	}
	pageURL, err := s.telegraph.PublishChapter(ctx, referenceFromDomain(domainReference))
	if err != nil {
		return "", publicError(err)
	}
	return pageURL, nil
}

// ReadCachedChapterURL returns a previously prepared URL using database reads only.
func (s *Scripture) ReadCachedChapterURL(ctx context.Context, reference ChapterReference) (string, error) {
	if ctx == nil {
		return "", errors.New("scripture API context is nil")
	}
	domainReference, err := reference.toDomain()
	if err != nil {
		return "", err
	}
	if s == nil || s.telegraph == nil {
		return "", ErrNotConfigured
	}
	pageURL, err := s.telegraph.CachedChapterURL(ctx, referenceFromDomain(domainReference))
	if err != nil {
		return "", publicError(err)
	}
	return pageURL, nil
}

// RunTelegraphWorker runs the configured background worker.
func (s *Scripture) RunTelegraphWorker(ctx context.Context) error {
	if ctx == nil {
		return errors.New("scripture API context is nil")
	}
	if s == nil || s.worker == nil {
		return ErrNotConfigured
	}
	return s.worker.Run(ctx)
}

func publicError(err error) error {
	switch {
	case errors.Is(err, domain.ErrInvalidChapterReference):
		return ErrInvalidReference
	case errors.Is(err, domain.ErrChapterNotFound):
		return ErrChapterNotFound
	case errors.Is(err, domain.ErrTelegraphLinkNotFound):
		return ErrTelegraphLinkNotFound
	default:
		return err
	}
}

func cloneChapter(chapter Chapter) Chapter {
	if chapter.Verses != nil {
		chapter.Verses = append([]Verse{}, chapter.Verses...)
	}
	if chapter.Source.Copyright != nil {
		copyright := *chapter.Source.Copyright
		chapter.Source.Copyright = &copyright
	}
	return chapter
}

var (
	_ ChapterReader           = (*Scripture)(nil)
	_ ChapterPagePublisher    = (*Scripture)(nil)
	_ CachedChapterLinkReader = (*Scripture)(nil)
	_ TelegraphWorker         = (*Scripture)(nil)
)
