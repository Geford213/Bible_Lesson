package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
)

const maxTelegraphContentBytes = 64 << 10

type telegraphNode struct {
	Tag      string   `json:"tag"`
	Children []string `json:"children,omitempty"`
}

// ChapterPublisher creates Telegraph pages for already-persisted chapters and
// stores links by the checksum of the exact serialized Telegraph content.
type ChapterPublisher struct {
	chapters ports.ChapterStore
	links    ports.TelegraphLinkStore
	pages    ports.TelegraphPageCreator
}

// NewChapterPublisher creates the application use case for Telegraph publication.
func NewChapterPublisher(
	chapters ports.ChapterStore,
	links ports.TelegraphLinkStore,
	pages ports.TelegraphPageCreator,
) *ChapterPublisher {
	return &ChapterPublisher{chapters: chapters, links: links, pages: pages}
}

var _ ports.TelegraphPublisher = (*ChapterPublisher)(nil)

// PublishChapter returns a cached page URL or creates a page for a stored chapter.
// Offline chapters are never published because they do not have durable source provenance.
func (p *ChapterPublisher) PublishChapter(ctx context.Context, reference domain.ChapterReference) (string, error) {
	if p == nil || p.chapters == nil || p.links == nil || p.pages == nil {
		return "", fmt.Errorf("Scripture Telegraph publisher is not configured")
	}
	if err := reference.Validate(); err != nil {
		return "", err
	}
	chapter, err := p.chapters.GetChapter(ctx, reference)
	if err != nil {
		return "", fmt.Errorf("read persisted chapter before Telegraph publication: %w", err)
	}
	if err := validatePublishableChapter(chapter, reference); err != nil {
		return "", err
	}

	content, checksum, err := buildTelegraphPage(chapter)
	if err != nil {
		return "", err
	}
	existing, err := p.links.GetTelegraphLink(ctx, reference, checksum)
	if err == nil {
		if err := existing.Validate(); err != nil {
			return "", fmt.Errorf("stored Telegraph link is invalid: %w", err)
		}
		if existing.Reference != reference || existing.PageContentChecksum != checksum {
			return "", fmt.Errorf("%w: stored Telegraph link key does not match request", domain.ErrInvalidTelegraphLink)
		}
		return existing.PageURL, nil
	}
	if !errors.Is(err, domain.ErrTelegraphLinkNotFound) {
		return "", fmt.Errorf("read cached Telegraph link: %w", err)
	}

	title := fmt.Sprintf("%s — глава %d", chapter.BookName, reference.ChapterNumber)
	pageURL, err := p.pages.CreatePage(ctx, title, content)
	if err != nil {
		return "", fmt.Errorf("create Telegraph page: %w", err)
	}
	if !domain.IsTelegraphPageURL(pageURL) {
		return "", domain.ErrInvalidTelegraphLink
	}
	link := domain.TelegraphLink{
		Reference:           reference,
		PageContentChecksum: checksum,
		PageURL:              pageURL,
	}
	if err := link.Validate(); err != nil {
		return "", err
	}
	if err := p.links.SaveTelegraphLink(ctx, link); err != nil {
		return "", fmt.Errorf("save Telegraph page link: %w", err)
	}

	// Concurrent creators can race at the external API, which has no idempotency
	// key. The unique database key selects one canonical URL for subsequent reads.
	saved, err := p.links.GetTelegraphLink(ctx, reference, checksum)
	if err != nil {
		return "", fmt.Errorf("read canonical Telegraph page link: %w", err)
	}
	if err := saved.Validate(); err != nil {
		return "", fmt.Errorf("canonical Telegraph page link is invalid: %w", err)
	}
	if saved.Reference != reference || saved.PageContentChecksum != checksum {
		return "", fmt.Errorf("%w: canonical Telegraph link key does not match request", domain.ErrInvalidTelegraphLink)
	}
	return saved.PageURL, nil
}

// CachedChapterURL performs database reads only. It never loads an external
// chapter or makes an HTTP request, so it is safe for interactive rendering.
func (p *ChapterPublisher) CachedChapterURL(ctx context.Context, reference domain.ChapterReference) (string, error) {
	if p == nil || p.chapters == nil || p.links == nil {
		return "", fmt.Errorf("Scripture Telegraph cache is not configured")
	}
	if err := reference.Validate(); err != nil {
		return "", err
	}
	chapter, err := p.chapters.GetChapter(ctx, reference)
	if err != nil {
		return "", err
	}
	if err := validatePublishableChapter(chapter, reference); err != nil {
		return "", err
	}
	_, checksum, err := buildTelegraphPage(chapter)
	if err != nil {
		return "", err
	}
	link, err := p.links.GetTelegraphLink(ctx, reference, checksum)
	if err != nil {
		return "", err
	}
	if err := link.Validate(); err != nil {
		return "", fmt.Errorf("cached Telegraph link is invalid: %w", err)
	}
	if link.Reference != reference || link.PageContentChecksum != checksum {
		return "", fmt.Errorf("%w: cached Telegraph link key does not match request", domain.ErrInvalidTelegraphLink)
	}
	return link.PageURL, nil
}

func validatePublishableChapter(chapter domain.Chapter, reference domain.ChapterReference) error {
	if chapter.Reference != reference {
		return fmt.Errorf("%w: persisted chapter reference does not match request", domain.ErrInvalidChapter)
	}
	if err := chapter.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(chapter.Source.Provider) == "" || strings.TrimSpace(chapter.Source.Version) == "" {
		return fmt.Errorf("%w: Telegraph publication requires an externally sourced, persisted chapter", domain.ErrInvalidChapter)
	}
	return nil
}

func buildTelegraphPage(chapter domain.Chapter) ([]byte, domain.TelegraphContentChecksum, error) {
	nodes := make([]telegraphNode, 0, len(chapter.Verses))
	for _, verse := range chapter.Verses {
		nodes = append(nodes, telegraphNode{
			Tag:      "p",
			Children: []string{fmt.Sprintf("%d. %s", verse.Number, verse.Text)},
		})
	}
	content, err := json.Marshal(nodes)
	if err != nil {
		return nil, "", fmt.Errorf("serialize Telegraph page content: %w", err)
	}
	if len(content) > maxTelegraphContentBytes {
		return nil, "", fmt.Errorf("Telegraph page content exceeds the 64 KiB limit")
	}
	checksum := domain.NewTelegraphContentChecksum(content)
	return content, checksum, nil
}
