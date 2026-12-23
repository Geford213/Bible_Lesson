package postgres

import (
	"context"
	"fmt"
	"sort"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PublishedChapterReader struct {
	pool *pgxpool.Pool
}

var _ ports.PublishedChapterReader = (*PublishedChapterReader)(nil)

// NewPublishedChapterReader creates a read-only adapter for published Content & Catalog data.
func NewPublishedChapterReader(pool *pgxpool.Pool) *PublishedChapterReader {
	return &PublishedChapterReader{pool: pool}
}

// ListPublishedChapterReferences returns distinct Synodal chapter references from
// published and archived lesson versions. It does not modify Content & Catalog data.
func (r *PublishedChapterReader) ListPublishedChapterReferences(ctx context.Context) ([]domain.ChapterReference, error) {
	if r == nil || r.pool == nil {
		return nil, fmt.Errorf("Scripture published chapter reader is not configured")
	}

	rows, err := r.pool.Query(ctx, `
		SELECT DISTINCT bp.book_name, bp.chapter, COALESCE(bp.translation_name, '')
		FROM lesson_versions lv
		JOIN lesson_questions q ON q.lesson_version_id = lv.id
		JOIN question_bible_passages qbp ON qbp.question_id = q.id
		JOIN bible_passages bp ON bp.id = qbp.passage_id
		WHERE lv.status IN ('published', 'archived')
		ORDER BY bp.book_name, bp.chapter
	`)
	if err != nil {
		return nil, fmt.Errorf("query published Bible chapter references: %w", err)
	}
	defer rows.Close()

	seen := make(map[domain.ChapterReference]struct{})
	references := make([]domain.ChapterReference, 0)
	for rows.Next() {
		var bookName, translationName string
		var chapterNumber int
		if err := rows.Scan(&bookName, &chapterNumber, &translationName); err != nil {
			return nil, fmt.Errorf("scan published Bible chapter reference: %w", err)
		}
		if chapterNumber < 1 || !domain.IsSynodalTranslation(translationName) {
			continue
		}
		bookID, ok := domain.BookIDFromName(bookName)
		if !ok {
			continue
		}
		reference, err := domain.NewChapterReference(int(bookID), chapterNumber, "synodal")
		if err != nil {
			continue
		}
		if _, exists := seen[reference]; exists {
			continue
		}
		seen[reference] = struct{}{}
		references = append(references, reference)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate published Bible chapter references: %w", err)
	}
	sort.Slice(references, func(i, j int) bool {
		if references[i].BookID != references[j].BookID {
			return references[i].BookID < references[j].BookID
		}
		return references[i].ChapterNumber < references[j].ChapterNumber
	})
	return references, nil
}
