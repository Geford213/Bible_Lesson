package repository

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/bibletext"
	"github.com/jackc/pgx/v5"
)

func (r *CatalogRepository) PublishLessonVersion(ctx context.Context, versionID, publishedByStaffID int64) error {
	if versionID <= 0 || publishedByStaffID < 0 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать публикацию версии урока", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lessonID int64
	var versionNumber int
	var status string
	if err := tx.QueryRow(ctx, `
		SELECT lesson_id, version_number, status FROM lesson_versions WHERE id = $1 FOR UPDATE
	`, versionID).Scan(&lessonID, &versionNumber, &status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("проверить версию для публикации", err)
	}
	if status == "published" {
		return tx.Commit(ctx)
	}
	if status != "draft" {
		return ErrInvalidState
	}
	var lockedLessonID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM lessons WHERE id = $1 FOR UPDATE", lessonID).Scan(&lockedLessonID); err != nil {
		return mapDatabaseError("заблокировать урок для публикации", err)
	}

	var questionCount, invalidChoiceCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)::INTEGER,
		       count(*) FILTER (
		           WHERE q.answer_type IN ('single_choice', 'multiple_choice')
		             AND (SELECT count(*) FROM question_options o WHERE o.question_id = q.id) < 2
		       )::INTEGER
		FROM lesson_questions q
		WHERE q.lesson_version_id = $1
	`, versionID).Scan(&questionCount, &invalidChoiceCount); err != nil {
		return mapDatabaseError("проверить готовность урока к публикации", err)
	}
	if questionCount == 0 || invalidChoiceCount > 0 {
		return ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `
		UPDATE lesson_versions SET status = 'archived'
		WHERE lesson_id = $1 AND status = 'published'
	`, lessonID); err != nil {
		return mapDatabaseError("архивировать предыдущую опубликованную версию", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE lesson_versions SET status = 'published', published_at = now()
		WHERE id = $1 AND status = 'draft'
	`, versionID); err != nil {
		return mapDatabaseError("опубликовать новую версию урока", err)
	}
	if err := enqueueLessonVersionBibleChapters(ctx, tx, versionID); err != nil {
		return err
	}
	if publishedByStaffID > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'lesson_version.publish', 'lesson_version', $2,
			        jsonb_build_object('lesson_id', $3::bigint, 'version_number', $4::integer, 'status', 'published'))
		`, publishedByStaffID, versionID, lessonID, versionNumber); err != nil {
			return mapDatabaseError("записать аудит публикации версии урока", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать публикацию версии урока", err)
	}
	return nil
}

// enqueueLessonVersionBibleChapters records supported full-chapter links in the
// same transaction as lesson publication. It performs no external network calls.
func enqueueLessonVersionBibleChapters(ctx context.Context, tx pgx.Tx, versionID int64) error {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT bp.book_name, bp.chapter, COALESCE(bp.translation_name, '')
		FROM lesson_questions q
		JOIN question_bible_passages qbp ON qbp.question_id = q.id
		JOIN bible_passages bp ON bp.id = qbp.passage_id
		WHERE q.lesson_version_id = $1
		ORDER BY bp.book_name, bp.chapter
	`, versionID)
	if err != nil {
		return mapDatabaseError("получить библейские главы опубликованного урока", err)
	}
	type chapterKey struct {
		bookID  int
		chapter int
	}
	keys := make([]chapterKey, 0)
	seen := make(map[chapterKey]struct{})
	for rows.Next() {
		var bookName, translation string
		var chapter int
		if err := rows.Scan(&bookName, &chapter, &translation); err != nil {
			rows.Close()
			return mapDatabaseError("прочитать библейскую ссылку опубликованного урока", err)
		}
		if chapter <= 0 || !bibletext.IsSynodalTranslation(translation) {
			continue
		}
		bookID, ok := bibletext.BookID(bookName)
		if !ok {
			continue
		}
		key := chapterKey{bookID: bookID, chapter: chapter}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return mapDatabaseError("обойти библейские ссылки опубликованного урока", err)
	}
	rows.Close()

	for _, key := range keys {
		_, err := tx.Exec(ctx, `
			INSERT INTO bible_chapter_telegraph_jobs (translation_code, book_id, chapter_number)
			VALUES ('synodal', $1, $2)
			ON CONFLICT (translation_code, book_id, chapter_number) DO UPDATE
			SET status = 'queued',
			    attempts = 0,
			    available_at = now(),
			    lease_until = NULL,
			    lease_token = NULL,
			    last_error = NULL,
			    completed_at = NULL,
			    updated_at = now()
			WHERE bible_chapter_telegraph_jobs.status = 'completed'
		`, key.bookID, key.chapter)
		if err != nil {
			return mapDatabaseError("поставить главу опубликованного урока в очередь Telegraph", err)
		}
	}
	return nil
}

func (r *CatalogRepository) PublishCourse(ctx context.Context, courseID, publishedByStaffID int64) error {
	if courseID <= 0 || publishedByStaffID < 0 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать публикацию курса", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var slug, status string
	if err := tx.QueryRow(ctx, "SELECT slug, status FROM courses WHERE id = $1 FOR UPDATE", courseID).Scan(&slug, &status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("проверить курс для публикации", err)
	}
	if status == "published" {
		return tx.Commit(ctx)
	}
	if status != "draft" {
		return ErrInvalidState
	}
	var hasPublishedLesson bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM course_lessons cl
			JOIN lesson_versions lv ON lv.lesson_id = cl.lesson_id AND lv.status = 'published'
			WHERE cl.course_id = $1
		)
	`, courseID).Scan(&hasPublishedLesson); err != nil {
		return mapDatabaseError("проверить уроки курса перед публикацией", err)
	}
	if !hasPublishedLesson {
		return ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `
		UPDATE courses SET status = 'published', published_at = now(), updated_at = now()
		WHERE id = $1 AND status = 'draft'
	`, courseID); err != nil {
		return mapDatabaseError("опубликовать курс", err)
	}
	if publishedByStaffID > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'course.publish', 'course', $2,
			        jsonb_build_object('slug', $3::text, 'status', 'published'))
		`, publishedByStaffID, courseID, slug); err != nil {
			return mapDatabaseError("записать аудит публикации курса", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать публикацию курса", err)
	}
	return nil
}
