package postgres

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

type courseRunSnapshotFixture struct {
	courseID  int64
	lessonIDs []int64
}

func courseRunSnapshotTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; course run snapshot integration tests require PostgreSQL")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	if !strings.Contains(strings.ToLower(config.ConnConfig.Database), "test") {
		t.Fatalf("refusing course snapshot integration test against non-test database %q", config.ConnConfig.Database)
	}
	config.MaxConns = 3
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatalf("create course snapshot test pool: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping course snapshot test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newCourseRunSnapshotFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, status string) *courseRunSnapshotFixture {
	t.Helper()

	fixture := &courseRunSnapshotFixture{}
	var publishedAt any
	if status != domain.CourseStatusDraft {
		publishedAt = time.Now().UTC()
	}
	slug := fmt.Sprintf("course-run-snapshot-%d", time.Now().UnixNano())
	err := pool.QueryRow(ctx, `
		INSERT INTO courses (slug, title, status, published_at, category_id)
		SELECT $1, $2, $3, $4, id
		FROM course_categories
		WHERE is_default = TRUE
		RETURNING id
	`, slug, "Course run snapshot fixture", status, publishedAt).Scan(&fixture.courseID)
	if err != nil {
		t.Fatalf("create course snapshot fixture: %v", err)
	}

	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if _, err := pool.Exec(cleanupCtx, "DELETE FROM course_lessons WHERE course_id = $1", fixture.courseID); err != nil {
			t.Errorf("delete course snapshot lesson links: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM courses WHERE id = $1", fixture.courseID); err != nil {
			t.Errorf("delete course snapshot course: %v", err)
		}
		for _, lessonID := range fixture.lessonIDs {
			if _, err := pool.Exec(cleanupCtx, `
				DELETE FROM lesson_questions
				WHERE lesson_version_id IN (
					SELECT id FROM lesson_versions WHERE lesson_id = $1
				)
			`, lessonID); err != nil {
				t.Errorf("delete course snapshot questions for lesson %d: %v", lessonID, err)
			}
			if _, err := pool.Exec(cleanupCtx, "DELETE FROM lesson_versions WHERE lesson_id = $1", lessonID); err != nil {
				t.Errorf("delete course snapshot versions for lesson %d: %v", lessonID, err)
			}
			if _, err := pool.Exec(cleanupCtx, "DELETE FROM lessons WHERE id = $1", lessonID); err != nil {
				t.Errorf("delete course snapshot lesson %d: %v", lessonID, err)
			}
		}
	})

	return fixture
}

func (f *courseRunSnapshotFixture) addLesson(t *testing.T, ctx context.Context, pool *pgxpool.Pool, position int) int64 {
	t.Helper()
	var lessonID int64
	if err := pool.QueryRow(ctx, "INSERT INTO lessons DEFAULT VALUES RETURNING id").Scan(&lessonID); err != nil {
		t.Fatalf("create course snapshot lesson: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"INSERT INTO course_lessons (course_id, lesson_id, position) VALUES ($1, $2, $3)",
		f.courseID, lessonID, position,
	); err != nil {
		t.Fatalf("attach course snapshot lesson: %v", err)
	}
	f.lessonIDs = append(f.lessonIDs, lessonID)
	return lessonID
}

func addCourseRunSnapshotVersion(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	lessonID int64,
	versionNumber int,
	status string,
	questionCount int,
) int64 {
	t.Helper()
	var publishedAt any
	if status != domain.LessonVersionStatusDraft {
		publishedAt = time.Now().UTC()
	}
	var versionID int64
	err := pool.QueryRow(ctx, `
		INSERT INTO lesson_versions (lesson_id, version_number, title, status, published_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, lessonID, versionNumber, fmt.Sprintf("Lesson version %d", versionNumber), status, publishedAt).Scan(&versionID)
	if err != nil {
		t.Fatalf("create lesson version %d (%s): %v", versionNumber, status, err)
	}
	for number := 1; number <= questionCount; number++ {
		if _, err := pool.Exec(ctx, `
			INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer)
			VALUES ($1, $2, $3, $4)
		`, versionID, number, fmt.Sprintf("Question %d?", number), "fixture-only"); err != nil {
			t.Fatalf("create question %d for version %d: %v", number, versionID, err)
		}
	}
	return versionID
}

func TestGetPublishedCourseRunSnapshotReturnsCompleteOrderedPublishedVersions(t *testing.T) {
	pool := courseRunSnapshotTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	fixture := newCourseRunSnapshotFixture(t, ctx, pool, domain.CourseStatusPublished)
	firstLessonID := fixture.addLesson(t, ctx, pool, 10)
	secondLessonID := fixture.addLesson(t, ctx, pool, 30)

	firstVersionID := addCourseRunSnapshotVersion(
		t, ctx, pool, firstLessonID, 1, domain.LessonVersionStatusPublished, 1,
	)
	archivedVersionID := addCourseRunSnapshotVersion(
		t, ctx, pool, secondLessonID, 1, domain.LessonVersionStatusArchived, 1,
	)
	publishedVersionID := addCourseRunSnapshotVersion(
		t, ctx, pool, secondLessonID, 2, domain.LessonVersionStatusPublished, 2,
	)
	draftVersionID := addCourseRunSnapshotVersion(
		t, ctx, pool, secondLessonID, 3, domain.LessonVersionStatusDraft, 0,
	)

	repository := NewCatalogRepository(pool, nil)
	course, lessons, err := repository.GetPublishedCourseRunSnapshot(ctx, fixture.courseID)
	if err != nil {
		t.Fatalf("GetPublishedCourseRunSnapshot(): %v", err)
	}
	if course.ID != fixture.courseID || course.Title != "Course run snapshot fixture" ||
		course.Status != domain.CourseStatusPublished || course.LessonCount != 2 {
		t.Fatalf("unexpected course projection: %+v", course)
	}
	if len(lessons) != 2 {
		t.Fatalf("snapshot contains %d lessons, want 2: %+v", len(lessons), lessons)
	}
	if lessons[0].ID != firstLessonID || lessons[0].LessonVersionID != firstVersionID ||
		lessons[0].Position != 10 || lessons[0].VersionNumber != 1 || lessons[0].QuestionCount != 1 {
		t.Fatalf("first lesson is not the first ordered published version: %+v", lessons[0])
	}
	if lessons[1].ID != secondLessonID || lessons[1].LessonVersionID != publishedVersionID ||
		lessons[1].LessonVersionID == archivedVersionID || lessons[1].LessonVersionID == draftVersionID ||
		lessons[1].Position != 30 || lessons[1].VersionNumber != 2 || lessons[1].QuestionCount != 2 {
		t.Fatalf("second lesson did not select its published version: %+v", lessons[1])
	}
	if lessons[0].PublishedAt == nil || lessons[1].PublishedAt == nil {
		t.Fatalf("published timestamps were not populated: %+v", lessons)
	}

	// Snapshot reads must not mutate published, archived, or draft content.
	var archivedStatus, publishedStatus, draftStatus string
	if err := pool.QueryRow(ctx, "SELECT status FROM lesson_versions WHERE id = $1", archivedVersionID).Scan(&archivedStatus); err != nil {
		t.Fatalf("read archived version status: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT status FROM lesson_versions WHERE id = $1", publishedVersionID).Scan(&publishedStatus); err != nil {
		t.Fatalf("read published version status: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT status FROM lesson_versions WHERE id = $1", draftVersionID).Scan(&draftStatus); err != nil {
		t.Fatalf("read draft version status: %v", err)
	}
	if archivedStatus != domain.LessonVersionStatusArchived ||
		publishedStatus != domain.LessonVersionStatusPublished ||
		draftStatus != domain.LessonVersionStatusDraft {
		t.Fatalf("snapshot read changed version lifecycle state: archived=%q published=%q draft=%q",
			archivedStatus, publishedStatus, draftStatus)
	}
}

func TestGetPublishedCourseRunSnapshotRejectsIncompleteCourses(t *testing.T) {
	pool := courseRunSnapshotTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	repository := NewCatalogRepository(pool, nil)

	t.Run("empty course", func(t *testing.T) {
		fixture := newCourseRunSnapshotFixture(t, ctx, pool, domain.CourseStatusPublished)
		course, lessons, err := repository.GetPublishedCourseRunSnapshot(ctx, fixture.courseID)
		if err != ErrInvalidState || course.ID != 0 || lessons != nil {
			t.Fatalf("empty course result = (%+v, %+v, %v), want empty result and ErrInvalidState", course, lessons, err)
		}
	})

	t.Run("missing published version", func(t *testing.T) {
		fixture := newCourseRunSnapshotFixture(t, ctx, pool, domain.CourseStatusPublished)
		lessonID := fixture.addLesson(t, ctx, pool, 1)
		addCourseRunSnapshotVersion(t, ctx, pool, lessonID, 1, domain.LessonVersionStatusDraft, 1)
		course, lessons, err := repository.GetPublishedCourseRunSnapshot(ctx, fixture.courseID)
		if err != ErrInvalidState || course.ID != 0 || lessons != nil {
			t.Fatalf("missing published version result = (%+v, %+v, %v), want empty result and ErrInvalidState", course, lessons, err)
		}
	})

	t.Run("published version without questions", func(t *testing.T) {
		fixture := newCourseRunSnapshotFixture(t, ctx, pool, domain.CourseStatusPublished)
		lessonID := fixture.addLesson(t, ctx, pool, 1)
		addCourseRunSnapshotVersion(t, ctx, pool, lessonID, 1, domain.LessonVersionStatusPublished, 0)
		course, lessons, err := repository.GetPublishedCourseRunSnapshot(ctx, fixture.courseID)
		if err != ErrInvalidState || course.ID != 0 || lessons != nil {
			t.Fatalf("version without questions result = (%+v, %+v, %v), want empty result and ErrInvalidState", course, lessons, err)
		}
	})

	t.Run("one incomplete lesson rejects the whole snapshot", func(t *testing.T) {
		fixture := newCourseRunSnapshotFixture(t, ctx, pool, domain.CourseStatusPublished)
		readyLessonID := fixture.addLesson(t, ctx, pool, 1)
		incompleteLessonID := fixture.addLesson(t, ctx, pool, 2)
		addCourseRunSnapshotVersion(t, ctx, pool, readyLessonID, 1, domain.LessonVersionStatusPublished, 1)
		addCourseRunSnapshotVersion(t, ctx, pool, incompleteLessonID, 1, domain.LessonVersionStatusPublished, 0)
		course, lessons, err := repository.GetPublishedCourseRunSnapshot(ctx, fixture.courseID)
		if err != ErrInvalidState || course.ID != 0 || lessons != nil {
			t.Fatalf("partially ready course result = (%+v, %+v, %v), want empty result and ErrInvalidState", course, lessons, err)
		}
	})
}

func TestGetPublishedCourseRunSnapshotNotFoundAndUnpublishedCourses(t *testing.T) {
	pool := courseRunSnapshotTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	repository := NewCatalogRepository(pool, nil)

	t.Run("nonexistent course", func(t *testing.T) {
		course, lessons, err := repository.GetPublishedCourseRunSnapshot(ctx, int64(9223372036854775807))
		if err != ErrNotFound || course.ID != 0 || lessons != nil {
			t.Fatalf("nonexistent course result = (%+v, %+v, %v), want empty result and ErrNotFound", course, lessons, err)
		}
	})

	t.Run("unpublished course", func(t *testing.T) {
		fixture := newCourseRunSnapshotFixture(t, ctx, pool, domain.CourseStatusDraft)
		course, lessons, err := repository.GetPublishedCourseRunSnapshot(ctx, fixture.courseID)
		if err != ErrNotFound || course.ID != 0 || lessons != nil {
			t.Fatalf("unpublished course result = (%+v, %+v, %v), want empty result and ErrNotFound", course, lessons, err)
		}
	})

	t.Run("invalid course id", func(t *testing.T) {
		course, lessons, err := repository.GetPublishedCourseRunSnapshot(ctx, 0)
		if err != ErrInvalidInput || course.ID != 0 || lessons != nil {
			t.Fatalf("invalid course ID result = (%+v, %+v, %v), want empty result and ErrInvalidInput", course, lessons, err)
		}
	})
}
