package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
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
	if err := enqueueLessonVersionBibleChapters(ctx, tx, versionID, r.bibleChapterResolver); err != nil {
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
func enqueueLessonVersionBibleChapters(ctx context.Context, tx pgx.Tx, versionID int64, resolver ports.BibleChapterReferenceResolver) error {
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
		translationCode string
		bookID          int
		chapter         int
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
		if chapter <= 0 {
			continue
		}
		if resolver == nil {
			rows.Close()
			return fmt.Errorf("content catalog: Bible chapter reference resolver is not configured")
		}
		reference, ok := resolver.ResolveBibleChapter(bookName, translation)
		translationCode := strings.TrimSpace(reference.TranslationCode)
		if !ok || reference.BookID <= 0 || translationCode == "" {
			continue
		}
		key := chapterKey{translationCode: translationCode, bookID: reference.BookID, chapter: chapter}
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
			VALUES ($1, $2, $3)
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
		`, key.translationCode, key.bookID, key.chapter)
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

	var slug, courseStatus string
	if err := tx.QueryRow(ctx, "SELECT slug, status FROM courses WHERE id = $1 FOR UPDATE", courseID).Scan(&slug, &courseStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("проверить курс для публикации", err)
	}
	if courseStatus != "draft" && courseStatus != "published" {
		return ErrInvalidState
	}

	// Publish the latest prepared version of every lesson in one transaction.
	// Locking the course row serializes this operation with lesson creation.
	rows, err := tx.Query(ctx, `
		SELECT l.id, lv.id, lv.version_number
		FROM course_lessons cl
		JOIN lessons l ON l.id = cl.lesson_id
		JOIN LATERAL (
			SELECT id, version_number, status
			FROM lesson_versions
			WHERE lesson_id = l.id
			ORDER BY version_number DESC, id DESC
			LIMIT 1
		) lv ON lv.status = 'draft'
		WHERE cl.course_id = $1
		ORDER BY cl.position, l.id
	`, courseID)
	if err != nil {
		return mapDatabaseError("получить черновики уроков для публикации", err)
	}
	type draftLessonVersion struct {
		lessonID  int64
		versionID int64
		version   int
	}
	drafts := make([]draftLessonVersion, 0)
	for rows.Next() {
		var draft draftLessonVersion
		if err := rows.Scan(&draft.lessonID, &draft.versionID, &draft.version); err != nil {
			rows.Close()
			return mapDatabaseError("прочитать черновик урока для публикации", err)
		}
		drafts = append(drafts, draft)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return mapDatabaseError("обойти черновики уроков для публикации", err)
	}
	rows.Close()

	publishedDraftCount := 0
	for _, draft := range drafts {
		var lockedStatus string
		if err := tx.QueryRow(ctx, `
			SELECT status FROM lesson_versions WHERE id = $1 AND lesson_id = $2 FOR UPDATE
		`, draft.versionID, draft.lessonID).Scan(&lockedStatus); err != nil {
			return mapDatabaseError("заблокировать черновую версию урока", err)
		}
		if lockedStatus != "draft" {
			continue
		}
		var lockedLessonID int64
		if err := tx.QueryRow(ctx, "SELECT id FROM lessons WHERE id = $1 FOR UPDATE", draft.lessonID).Scan(&lockedLessonID); err != nil {
			return mapDatabaseError("заблокировать урок для публикации в составе курса", err)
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
		`, draft.versionID).Scan(&questionCount, &invalidChoiceCount); err != nil {
			return mapDatabaseError("проверить готовность чернового урока", err)
		}
		if questionCount == 0 || invalidChoiceCount > 0 {
			return ErrInvalidState
		}

		if _, err := tx.Exec(ctx, `
			UPDATE lesson_versions SET status = 'archived'
			WHERE lesson_id = $1 AND status = 'published'
		`, draft.lessonID); err != nil {
			return mapDatabaseError("архивировать предыдущую версию урока", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE lesson_versions SET status = 'published', published_at = now()
			WHERE id = $1 AND status = 'draft'
		`, draft.versionID); err != nil {
			return mapDatabaseError("опубликовать черновик урока", err)
		}
		if err := enqueueLessonVersionBibleChapters(ctx, tx, draft.versionID, r.bibleChapterResolver); err != nil {
			return err
		}
		if publishedByStaffID > 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
				VALUES ($1, 'lesson_version.publish', 'lesson_version', $2,
				        jsonb_build_object('lesson_id', $3::bigint, 'version_number', $4::integer,
				                           'status', 'published', 'published_with_course', $5::bigint))
			`, publishedByStaffID, draft.versionID, draft.lessonID, draft.version, courseID); err != nil {
				return mapDatabaseError("записать аудит публикации урока в составе курса", err)
			}
		}
		publishedDraftCount++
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
		return mapDatabaseError("проверить опубликованные уроки курса", err)
	}
	if !hasPublishedLesson {
		return ErrInvalidState
	}

	if courseStatus == "draft" {
		if _, err := tx.Exec(ctx, `
			UPDATE courses SET status = 'published', published_at = now(), updated_at = now()
			WHERE id = $1 AND status = 'draft'
		`, courseID); err != nil {
			return mapDatabaseError("опубликовать курс", err)
		}
	} else if publishedDraftCount > 0 {
		if _, err := tx.Exec(ctx, "UPDATE courses SET updated_at = now() WHERE id = $1", courseID); err != nil {
			return mapDatabaseError("обновить дату изменения расширенного курса", err)
		}
	}

	if publishedByStaffID > 0 && (courseStatus == "draft" || publishedDraftCount > 0) {
		action := "course.publish"
		if courseStatus == "published" {
			action = "course.extend"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, $2, 'course', $3,
			        jsonb_build_object('slug', $4::text, 'status', 'published',
			                           'published_lesson_count', $5::integer))
		`, publishedByStaffID, action, courseID, slug, publishedDraftCount); err != nil {
			return mapDatabaseError("записать аудит публикации или расширения курса", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать публикацию курса", err)
	}
	return nil
}
