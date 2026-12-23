package postgres

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ListPublishedCourseLessons returns the published lesson-version snapshot
// currently attached to a published course, ordered by the course position.
func (r *CatalogRepository) ListPublishedCourseLessons(ctx context.Context, courseID int64) ([]domain.CourseLesson, error) {
	if courseID <= 0 {
		return nil, ErrInvalidInput
	}
	if _, err := r.GetPublishedCourseByID(ctx, courseID); err != nil {
		return nil, err
	}

	rows, err := r.pool.Query(ctx, `
		SELECT c.title, l.id, lv.id, lv.version_number, cl.position,
		       lv.title, lv.published_at
		FROM courses c
		JOIN course_lessons cl ON cl.course_id = c.id
		JOIN lessons l ON l.id = cl.lesson_id
		JOIN lesson_versions lv ON lv.lesson_id = l.id AND lv.status = 'published'
		WHERE c.id = $1 AND c.status = 'published'
		ORDER BY cl.position, l.id
	`, courseID)
	if err != nil {
		return nil, mapDatabaseError("получить опубликованные уроки курса для прохождения", err)
	}
	defer rows.Close()

	lessons := make([]domain.CourseLesson, 0)
	for rows.Next() {
		var lesson domain.CourseLesson
		var publishedAt pgtype.Timestamptz
		if err := rows.Scan(
			&lesson.CourseTitle, &lesson.LessonID, &lesson.LessonVersionID,
			&lesson.VersionNumber, &lesson.Position, &lesson.Title, &publishedAt,
		); err != nil {
			return nil, mapDatabaseError("прочитать опубликованный урок курса для прохождения", err)
		}
		if publishedAt.Valid {
			lesson.PublishedAt = publishedAt.Time
		}
		lessons = append(lessons, lesson)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти опубликованные уроки курса для прохождения", err)
	}
	return lessons, nil
}

// GetLessonVersionByID returns the exact requested immutable version. Archived
// versions remain readable so existing course runs retain their frozen content.
func (r *CatalogRepository) GetLessonVersionByID(ctx context.Context, lessonID, versionID int64) (domain.LessonVersion, error) {
	if lessonID <= 0 || versionID <= 0 {
		return domain.LessonVersion{}, ErrInvalidInput
	}

	var version domain.LessonVersion
	var description pgtype.Text
	var createdBy pgtype.Int8
	var publishedAt pgtype.Timestamptz
	err := r.pool.QueryRow(ctx, `
		SELECT id, lesson_id, version_number, title, description, status,
		       created_by_staff_id, created_at, published_at
		FROM lesson_versions
		WHERE lesson_id = $1
		  AND id = $2
		  AND status IN ('published', 'archived')
	`, lessonID, versionID).Scan(
		&version.ID, &version.LessonID, &version.VersionNumber, &version.Title,
		&description, &version.Status, &createdBy, &version.CreatedAt, &publishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.LessonVersion{}, ErrNotFound
		}
		return domain.LessonVersion{}, mapDatabaseError("получить точную версию урока", err)
	}
	if description.Valid {
		value := description.String
		version.Description = &value
	}
	if createdBy.Valid {
		value := createdBy.Int64
		version.CreatedByStaffID = &value
	}
	if publishedAt.Valid {
		value := publishedAt.Time
		version.PublishedAt = &value
	}
	return version, nil
}
