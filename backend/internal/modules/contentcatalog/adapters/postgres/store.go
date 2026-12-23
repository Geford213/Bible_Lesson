package postgres

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store composes the PostgreSQL catalog and question-content adapters into
// the ports consumed by Content & Catalog application services.
type Store struct {
	*CatalogRepository
	*ContentRepository
}

func NewStore(pool *pgxpool.Pool, resolver ports.BibleChapterReferenceResolver) *Store {
	return &Store{
		CatalogRepository: NewCatalogRepository(pool, resolver),
		ContentRepository: NewContentRepository(pool),
	}
}

func (s *Store) ListQuestionsForVersion(ctx context.Context, versionID int64) ([]domain.LessonQuestion, error) {
	return s.ContentRepository.ListQuestionsForVersion(ctx, versionID)
}

func (s *Store) ListQuestionsForStaffVersion(ctx context.Context, versionID int64) ([]domain.LessonQuestion, error) {
	return s.ContentRepository.ListQuestionsForStaffVersion(ctx, versionID)
}

var (
	_ ports.CatalogReader         = (*Store)(nil)
	_ ports.LearningContentReader = (*Store)(nil)
	_ ports.StaffCatalogReader    = (*Store)(nil)
	_ ports.AuthoringStore        = (*Store)(nil)
)
