package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
	"github.com/jackc/pgx/v5"
)

type TelegraphLinkStore struct {
	db DB
}

var _ ports.TelegraphLinkStore = (*TelegraphLinkStore)(nil)

// NewTelegraphLinkStore creates an adapter for durable Telegraph page links.
func NewTelegraphLinkStore(db DB) *TelegraphLinkStore {
	return &TelegraphLinkStore{db: db}
}

// GetTelegraphLink looks up a page by the hash of its serialized Telegraph nodes.
// This hash is intentionally not the chapter-text checksum stored on bible_chapters.
func (s *TelegraphLinkStore) GetTelegraphLink(
	ctx context.Context,
	reference domain.ChapterReference,
	checksum domain.TelegraphContentChecksum,
) (domain.TelegraphLink, error) {
	if s == nil || s.db == nil {
		return domain.TelegraphLink{}, fmt.Errorf("Scripture PostgreSQL Telegraph link store is not configured")
	}
	if err := reference.Validate(); err != nil {
		return domain.TelegraphLink{}, err
	}
	if err := checksum.Validate(); err != nil {
		return domain.TelegraphLink{}, err
	}

	const query = `
		SELECT translation_code, book_id, chapter_number, content_sha256, page_url, created_at
		FROM bible_chapter_telegraph_links
		WHERE translation_code = $1
		  AND book_id = $2
		  AND chapter_number = $3
		  AND content_sha256 = $4
	`
	var translation string
	var bookID, chapterNumber int16
	var storedChecksum, pageURL string
	var createdAtTime pgtypeTimestamp
	err := s.db.QueryRow(
		ctx,
		query,
		reference.TranslationCode.String(),
		int(reference.BookID),
		reference.ChapterNumber,
		string(checksum),
	).Scan(&translation, &bookID, &chapterNumber, &storedChecksum, &pageURL, &createdAtTime)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.TelegraphLink{}, domain.ErrTelegraphLinkNotFound
		}
		return domain.TelegraphLink{}, fmt.Errorf("read Telegraph link from PostgreSQL: %w", err)
	}

	parsedChecksum, err := domain.ParseTelegraphContentChecksum(storedChecksum)
	if err != nil {
		return domain.TelegraphLink{}, fmt.Errorf("%w: stored Telegraph checksum is invalid", domain.ErrInvalidTelegraphLink)
	}
	link := domain.TelegraphLink{
		Reference: domain.ChapterReference{
			TranslationCode: domain.TranslationCode(translation),
			BookID:          domain.BookID(bookID),
			ChapterNumber:   int(chapterNumber),
		},
		PageContentChecksum: parsedChecksum,
		PageURL:             pageURL,
		CreatedAt:           createdAtTime.Time,
	}
	if err := link.Validate(); err != nil {
		return domain.TelegraphLink{}, fmt.Errorf("validate stored Telegraph link: %w", err)
	}
	return link, nil
}

// SaveTelegraphLink inserts a page link only while its chapter exists. A repeated
// key is idempotent and preserves the originally selected canonical URL.
func (s *TelegraphLinkStore) SaveTelegraphLink(ctx context.Context, link domain.TelegraphLink) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("Scripture PostgreSQL Telegraph link store is not configured")
	}
	if err := link.Validate(); err != nil {
		return err
	}

	const query = `
		INSERT INTO bible_chapter_telegraph_links (
			translation_code, book_id, chapter_number, content_sha256, page_url
		)
		SELECT $1, $2, $3, $4, $5
		WHERE EXISTS (
			SELECT 1
			FROM bible_chapters
			WHERE translation_code = $1 AND book_id = $2 AND chapter_number = $3
		)
		ON CONFLICT (translation_code, book_id, chapter_number, content_sha256)
		DO NOTHING
	`
	tag, err := s.db.Exec(
		ctx,
		query,
		link.Reference.TranslationCode.String(),
		int(link.Reference.BookID),
		link.Reference.ChapterNumber,
		string(link.PageContentChecksum),
		link.PageURL,
	)
	if err != nil {
		return mapDatabaseError("save Telegraph link", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	// INSERT ... DO NOTHING returns zero both for a duplicate and when no chapter
	// exists. Read the key to distinguish these cases.
	if _, err := s.GetTelegraphLink(ctx, link.Reference, link.PageContentChecksum); err == nil {
		return nil
	} else if errors.Is(err, domain.ErrTelegraphLinkNotFound) {
		return fmt.Errorf("%w: chapter must exist before its Telegraph link is saved", domain.ErrChapterNotFound)
	} else {
		return err
	}
}
