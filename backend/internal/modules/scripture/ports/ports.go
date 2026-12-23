// Package ports defines the application-facing contracts for Scripture adapters.
// Implementations belong in infrastructure/adapters and must not leak into domain.
package ports

import (
	"context"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

// ChapterStore persists canonical chapters. GetChapter should return
// domain.ErrInvalidChapterReference for invalid keys and
// domain.ErrChapterNotFound when the chapter does not exist.
type ChapterStore interface {
	GetChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error)
	SaveChapter(ctx context.Context, chapter domain.Chapter) error
}

// ChapterSource fetches a complete chapter from one external provider.
// The returned chapter must carry Source metadata identifying that provider
// and the exact source version used.
type ChapterSource interface {
	FetchChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error)
}

// OfflineChapterSource loads a bundled chapter without contacting external services.
// Offline results may omit Source metadata and must not be persisted as provider data.
type OfflineChapterSource interface {
	LoadChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error)
}

// TelegraphPublisher creates or reuses a full-chapter Telegraph page and returns
// its canonical HTTPS URL. Implementations must not expose access tokens to callers.
type TelegraphPublisher interface {
	PublishChapter(ctx context.Context, reference domain.ChapterReference) (string, error)
}


// TelegraphPageCreator is the outbound boundary for creating a page through
// Telegraph's HTTP API. The content is pre-serialized Telegraph JSON nodes.
type TelegraphPageCreator interface {
	CreatePage(ctx context.Context, title string, content []byte) (string, error)
}

// TelegraphLinkStore stores URLs by the digest of serialized Telegraph page content.
// This digest is deliberately distinct from the normalized chapter-text digest.
// Missing links are reported as domain.ErrTelegraphLinkNotFound.
type TelegraphLinkStore interface {
	GetTelegraphLink(
		ctx context.Context,
		reference domain.ChapterReference,
		pageChecksum domain.TelegraphContentChecksum,
	) (domain.TelegraphLink, error)
	SaveTelegraphLink(ctx context.Context, link domain.TelegraphLink) error
}

// TelegraphQueue stores durable preparation requests. Claim must return
// domain.ErrNoPendingTelegraphJobs when no job can currently be leased.
// Enqueue reopens a completed job but must not reset active work. EnqueueIfMissing
// is a backfill operation and must not reset any existing row. Complete and Retry
// must enforce the lease token from the claimed job.
type TelegraphQueue interface {
	Enqueue(ctx context.Context, reference domain.ChapterReference) error
	EnqueueIfMissing(ctx context.Context, reference domain.ChapterReference) error
	Claim(ctx context.Context, leaseDuration time.Duration) (domain.TelegraphPreparationJob, error)
	Complete(ctx context.Context, job domain.TelegraphPreparationJob) error
	Retry(
		ctx context.Context,
		job domain.TelegraphPreparationJob,
		delay time.Duration,
		cause error,
	) error
}

// PublishedChapterReader reads references used by already-published content.
// It is a read-only boundary: the Scripture application decides how to enqueue them.
type PublishedChapterReader interface {
	ListPublishedChapterReferences(ctx context.Context) ([]domain.ChapterReference, error)
}
