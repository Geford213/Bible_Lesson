package contentcatalog

import (
	"context"
	"errors"
	"testing"

	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

type fakeSnapshotReader struct {
	snapshot contentcatalogapi.CourseRunSnapshot
	err      error
	calledID int64
}

func (reader *fakeSnapshotReader) GetPublishedCourseRunSnapshot(
	_ context.Context,
	courseID int64,
) (contentcatalogapi.CourseRunSnapshot, error) {
	reader.calledID = courseID
	return reader.snapshot, reader.err
}

func TestSnapshotReaderMapsExactPublishedLessonVersions(t *testing.T) {
	reader := &fakeSnapshotReader{
		snapshot: contentcatalogapi.CourseRunSnapshot{
			CourseID:    17,
			CourseTitle: "Курс",
			Lessons: []contentcatalogapi.CourseRunSnapshotLesson{
				{LessonID: 22, LessonVersionID: 302, Position: 2, QuestionCount: 15},
				{LessonID: 21, LessonVersionID: 301, Position: 1, QuestionCount: 15},
			},
		},
	}
	adapter := NewSnapshotReader(reader)

	lessons, err := adapter.GetPublishedCourseSnapshot(context.Background(), domain.CourseID(17))
	if err != nil {
		t.Fatalf("получить Content Catalog snapshot: %v", err)
	}
	if reader.calledID != 17 || len(lessons) != 2 {
		t.Fatalf("неверный вызов или количество уроков: course=%d lessons=%d", reader.calledID, len(lessons))
	}
	if lessons[0].LessonID() != 22 || lessons[0].LessonVersionID() != 302 ||
		lessons[1].LessonID() != 21 || lessons[1].LessonVersionID() != 301 {
		t.Fatalf("адаптер изменил порядок или версии Content Catalog: %+v", lessons)
	}
}

func TestSnapshotReaderRejectsIncompleteSnapshot(t *testing.T) {
	tests := []struct {
		name     string
		snapshot contentcatalogapi.CourseRunSnapshot
	}{
		{
			name: "wrong course",
			snapshot: contentcatalogapi.CourseRunSnapshot{
				CourseID: 18,
				Lessons: []contentcatalogapi.CourseRunSnapshotLesson{
					{LessonID: 21, LessonVersionID: 301, Position: 1, QuestionCount: 15},
				},
			},
		},
		{
			name: "no questions",
			snapshot: contentcatalogapi.CourseRunSnapshot{
				CourseID: 17,
				Lessons: []contentcatalogapi.CourseRunSnapshotLesson{
					{LessonID: 21, LessonVersionID: 301, Position: 1, QuestionCount: 0},
				},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adapter := NewSnapshotReader(&fakeSnapshotReader{snapshot: test.snapshot})
			if _, err := adapter.GetPublishedCourseSnapshot(context.Background(), domain.CourseID(17)); !errors.Is(err, domain.ErrInvalidState) {
				t.Fatalf("ожидалась ErrInvalidState, получено %v", err)
			}
		})
	}
}

func TestSnapshotReaderMapsCatalogNotFound(t *testing.T) {
	adapter := NewSnapshotReader(&fakeSnapshotReader{err: contentcatalogapi.ErrNotFound})
	if _, err := adapter.GetPublishedCourseSnapshot(context.Background(), domain.CourseID(17)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("ожидалась domain.ErrNotFound, получено %v", err)
	}
}

func TestSnapshotReaderRejectsInvalidCourseID(t *testing.T) {
	adapter := NewSnapshotReader(&fakeSnapshotReader{})
	if _, err := adapter.GetPublishedCourseSnapshot(context.Background(), domain.CourseID(0)); !errors.Is(err, domain.ErrInvalidIdentifier) {
		t.Fatalf("ожидалась ErrInvalidIdentifier, получено %v", err)
	}
}
