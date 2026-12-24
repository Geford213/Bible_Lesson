package contentcatalog

import (
	"context"
	"errors"
	"fmt"

	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

// SnapshotReader adapts Content Catalog's public atomic snapshot API to
// Learning's published-content port. It never queries catalog-owned tables.
type SnapshotReader struct {
	reader contentcatalogapi.CourseRunSnapshotReader
}

func NewSnapshotReader(reader contentcatalogapi.CourseRunSnapshotReader) *SnapshotReader {
	if reader == nil {
		return nil
	}
	return &SnapshotReader{reader: reader}
}

func (adapter *SnapshotReader) GetPublishedCourseSnapshot(
	ctx context.Context,
	courseID domain.CourseID,
) ([]domain.CourseRunLesson, error) {
	if adapter == nil || adapter.reader == nil {
		return nil, domain.ErrInvalidState
	}
	if !courseID.IsValid() {
		return nil, domain.ErrInvalidIdentifier
	}

	snapshot, err := adapter.reader.GetPublishedCourseRunSnapshot(ctx, int64(courseID))
	if err != nil {
		return nil, mapContentCatalogError(err)
	}
	if snapshot.CourseID != int64(courseID) || len(snapshot.Lessons) == 0 {
		return nil, domain.ErrInvalidState
	}

	lessons := make([]domain.CourseRunLesson, 0, len(snapshot.Lessons))
	for _, published := range snapshot.Lessons {
		if published.QuestionCount <= 0 {
			return nil, domain.ErrInvalidState
		}
		lessonID, err := domain.NewLessonID(published.LessonID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
		}
		versionID, err := domain.NewLessonVersionID(published.LessonVersionID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
		}
		position, err := domain.NewLessonPosition(published.Position)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
		}
		lesson, err := domain.NewCourseRunLesson(lessonID, versionID, position)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
		}
		lessons = append(lessons, lesson)
	}
	return lessons, nil
}

func mapContentCatalogError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, contentcatalogapi.ErrNotFound):
		return fmt.Errorf("%w: %w", domain.ErrNotFound, err)
	case errors.Is(err, contentcatalogapi.ErrInvalidInput):
		return fmt.Errorf("%w: %w", domain.ErrInvalidIdentifier, err)
	case errors.Is(err, contentcatalogapi.ErrInvalidState),
		errors.Is(err, contentcatalogapi.ErrConflict):
		return fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
	default:
		return err
	}
}

var _ ports.PublishedCourseSnapshotReader = (*SnapshotReader)(nil)
