package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// DB is the minimal PostgreSQL query surface required by ChapterStore.
// *pgxpool.Pool and pgx.Tx both satisfy it.
type DB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type ChapterStore struct {
	db DB
}

type storedVerse struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

var _ ports.ChapterStore = (*ChapterStore)(nil)

// NewChapterStore creates a Scripture chapter adapter around a pgx pool or transaction.
func NewChapterStore(db DB) *ChapterStore {
	return &ChapterStore{db: db}
}

// GetChapter reads one chapter and reconstructs the Scripture domain aggregate.
func (s *ChapterStore) GetChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	if s == nil || s.db == nil {
		return domain.Chapter{}, fmt.Errorf("Scripture PostgreSQL chapter store is not configured")
	}
	if err := reference.Validate(); err != nil {
		return domain.Chapter{}, err
	}

	const query = `
		SELECT translation_code, book_id, book_name, chapter_number, verses,
		       source_provider, source_version, source_copyright, content_sha256,
		       fetched_at, created_at, updated_at
		FROM bible_chapters
		WHERE translation_code = $1 AND book_id = $2 AND chapter_number = $3
	`

	var translationCode, bookName, provider, version, checksum string
	var bookID, chapterNumber int16
	var versesJSON []byte
	var copyright pgtype.Text
	var fetchedAt, createdAt, updatedAt time.Time
	err := s.db.QueryRow(
		ctx,
		query,
		reference.TranslationCode.String(),
		int(reference.BookID),
		reference.ChapterNumber,
	).Scan(
		&translationCode,
		&bookID,
		&bookName,
		&chapterNumber,
		&versesJSON,
		&provider,
		&version,
		&copyright,
		&checksum,
		&fetchedAt,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Chapter{}, domain.ErrChapterNotFound
		}
		return domain.Chapter{}, fmt.Errorf("read Scripture chapter: %w", err)
	}

	if translationCode != reference.TranslationCode.String() ||
		int(bookID) != int(reference.BookID) ||
		int(chapterNumber) != reference.ChapterNumber {
		return domain.Chapter{}, fmt.Errorf("%w: PostgreSQL returned a different chapter key", domain.ErrInvalidChapter)
	}

	var stored []storedVerse
	if err := json.Unmarshal(versesJSON, &stored); err != nil {
		return domain.Chapter{}, fmt.Errorf("%w: decode stored Scripture verses: %v", domain.ErrInvalidChapter, err)
	}
	verses := make([]domain.Verse, len(stored))
	for index, item := range stored {
		verses[index] = domain.Verse{Number: item.Number, Text: item.Text}
	}
	chapter, err := domain.NewChapter(reference, bookName, verses)
	if err != nil {
		return domain.Chapter{}, fmt.Errorf("reconstruct stored Scripture chapter: %w", err)
	}
	chapter.Source = domain.SourceMetadata{
		Provider: provider,
		Version:  version,
	}
	if copyright.Valid {
		value := copyright.String
		chapter.Source.Copyright = &value
	}
	chapter.ContentChecksum, err = domain.ParseContentChecksum(checksum)
	if err != nil {
		return domain.Chapter{}, fmt.Errorf("%w: stored chapter checksum: %v", domain.ErrInvalidChapter, err)
	}
	chapter.FetchedAt = fetchedAt.UTC()
	chapter.CreatedAt = createdAt.UTC()
	chapter.UpdatedAt = updatedAt.UTC()
	if err := chapter.Validate(); err != nil {
		return domain.Chapter{}, fmt.Errorf("validate stored Scripture chapter: %w", err)
	}
	return chapter, nil
}

// SaveChapter inserts or updates a chapter. Re-saving identical values is idempotent
// and does not change updated_at, matching the legacy repository behavior.
func (s *ChapterStore) SaveChapter(ctx context.Context, input domain.Chapter) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("Scripture PostgreSQL chapter store is not configured")
	}
	chapter := input.Clone()
	chapter.BookName = strings.TrimSpace(chapter.BookName)
	chapter.Source.Provider = strings.ToLower(strings.TrimSpace(chapter.Source.Provider))
	chapter.Source.Version = strings.TrimSpace(chapter.Source.Version)
	chapter.ContentChecksum, _ = domain.ParseContentChecksum(string(chapter.ContentChecksum))
	if chapter.Source.Copyright != nil {
		value := strings.TrimSpace(*chapter.Source.Copyright)
		if value == "" {
			chapter.Source.Copyright = nil
		} else {
			chapter.Source.Copyright = &value
		}
	}
	if chapter.FetchedAt.IsZero() {
		return fmt.Errorf("%w: fetched_at is required", domain.ErrInvalidChapter)
	}
	if chapter.Source.Provider == "" || chapter.Source.Version == "" {
		return fmt.Errorf("%w: external source provider and version are required for persistence", domain.ErrInvalidChapter)
	}
	switch chapter.Source.Provider {
	case "midvash":
		if chapter.Source.Version != "synodal" {
			return fmt.Errorf("%w: unsupported Midvash version %q", domain.ErrInvalidChapter, chapter.Source.Version)
		}
	case "getbible":
		if chapter.Source.Version != "Synodal Translation (1876)" {
			return fmt.Errorf("%w: unsupported GetBible version %q", domain.ErrInvalidChapter, chapter.Source.Version)
		}
	default:
		return fmt.Errorf("%w: unsupported provider %q", domain.ErrInvalidChapter, chapter.Source.Provider)
	}
	if err := chapter.Validate(); err != nil {
		return err
	}
	if err := chapter.ContentChecksum.Validate(); err != nil {
		return fmt.Errorf("%w: chapter checksum is required: %v", domain.ErrInvalidChapter, err)
	}

	verses := make([]storedVerse, len(chapter.Verses))
	for index, verse := range chapter.Verses {
		verses[index] = storedVerse{Number: verse.Number, Text: verse.Text}
	}
	versesJSON, err := json.Marshal(verses)
	if err != nil {
		return fmt.Errorf("encode Scripture chapter verses: %w", err)
	}

	const query = `
		INSERT INTO bible_chapters (
			translation_code, book_id, book_name, chapter_number, verses,
			source_provider, source_version, source_copyright, content_sha256, fetched_at
		)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8, $9, $10)
		ON CONFLICT (translation_code, book_id, chapter_number)
		DO UPDATE SET
			book_name = EXCLUDED.book_name,
			verses = EXCLUDED.verses,
			source_provider = EXCLUDED.source_provider,
			source_version = EXCLUDED.source_version,
			source_copyright = EXCLUDED.source_copyright,
			content_sha256 = EXCLUDED.content_sha256,
			fetched_at = EXCLUDED.fetched_at,
			updated_at = now()
		WHERE (
			bible_chapters.book_name,
			bible_chapters.verses,
			bible_chapters.source_provider,
			bible_chapters.source_version,
			bible_chapters.source_copyright,
			bible_chapters.content_sha256,
			bible_chapters.fetched_at
		) IS DISTINCT FROM (
			EXCLUDED.book_name,
			EXCLUDED.verses,
			EXCLUDED.source_provider,
			EXCLUDED.source_version,
			EXCLUDED.source_copyright,
			EXCLUDED.content_sha256,
			EXCLUDED.fetched_at
		)
	`

	_, err = s.db.Exec(
		ctx,
		query,
		chapter.Reference.TranslationCode.String(),
		int(chapter.Reference.BookID),
		chapter.BookName,
		chapter.Reference.ChapterNumber,
		string(versesJSON),
		chapter.Source.Provider,
		chapter.Source.Version,
		optionalStringValue(chapter.Source.Copyright),
		string(chapter.ContentChecksum),
		chapter.FetchedAt.UTC(),
	)
	if err != nil {
		return mapDatabaseError("save Scripture chapter", err)
	}
	return nil
}

func optionalStringValue(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func mapDatabaseError(operation string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23514", "22P02", "22003":
			return fmt.Errorf("%s: %w", operation, domain.ErrInvalidChapter)
		}
	}
	return fmt.Errorf("%s: %w", operation, err)
}
