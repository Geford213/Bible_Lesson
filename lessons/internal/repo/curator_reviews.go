package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
	"github.com/jackc/pgx/v5"
)

// ReviewAttempt принимает решение по последней попытке уже отправленного урока.
// Решение фиксируется отдельно и не меняет доступность урока для ученика.
func (r *CuratorLearningRepository) ReviewAttempt(
	ctx context.Context,
	params domain.ReviewAnswerAttemptParams,
) (domain.AnswerAttemptReview, error) {
	params.Feedback = strings.TrimSpace(params.Feedback)
	if params.CuratorStaffID <= 0 || params.AttemptID <= 0 ||
		(params.Decision != "approved" && params.Decision != "needs_revision") ||
		len(params.Feedback) > 4000 ||
		(params.Decision == "needs_revision" && params.Feedback == "") {
		return domain.AnswerAttemptReview{}, ErrInvalidInput
	}

	if r.users == nil { return domain.AnswerAttemptReview{}, errors.New("User Service authorization client is not configured") }
	var studentID int64
	if err := r.pool.QueryRow(ctx, `
		SELECT le.student_id FROM answer_attempts aa JOIN lesson_enrollments le ON le.id=aa.enrollment_id WHERE aa.id=$1
	`,params.AttemptID).Scan(&studentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return domain.AnswerAttemptReview{}, ErrNotFound }
		return domain.AnswerAttemptReview{}, mapDatabaseError("найти ученика по попытке ответа",err)
	}
	if err := r.users.AuthorizeAttemptReview(ctx,params.CuratorStaffID,studentID,params.AttemptID); err != nil { return domain.AnswerAttemptReview{}, ErrNotFound }
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.AnswerAttemptReview{}, mapDatabaseError("начать проверку ответа куратором", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()


	var enrollmentID, questionID, courseEnrollmentID, lessonVersionID int64
	var enrollmentStatus, courseStatus, mode, processingStatus string
	err = tx.QueryRow(ctx, `
		SELECT le.id, aa.question_id, ce.id, le.lesson_version_id,
		       le.status, ce.status, ce.mode, aa.processing_status
		FROM answer_attempts aa
		JOIN lesson_enrollments le
		  ON le.id = aa.enrollment_id AND le.lesson_version_id = aa.lesson_version_id
		JOIN course_enrollments ce ON ce.id = le.course_enrollment_id
		WHERE aa.id = $1
		FOR UPDATE OF aa, le, ce
	`, params.AttemptID).Scan(
		&enrollmentID, &questionID, &courseEnrollmentID, &lessonVersionID,
		&enrollmentStatus, &courseStatus, &mode, &processingStatus,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnswerAttemptReview{}, ErrNotFound
		}
		return domain.AnswerAttemptReview{}, mapDatabaseError("найти попытку для проверки куратором", err)
	}
	if mode != "curator" {
		return domain.AnswerAttemptReview{}, ErrNotFound
	}

	if err := r.users.AuthorizeAttemptReview(ctx,params.CuratorStaffID,studentID,params.AttemptID); err != nil { return domain.AnswerAttemptReview{}, ErrNotFound }

	// Повтор того же запроса возвращает уже сохранённое решение. Другое
	// решение по одной попытке запрещено: исправленный ответ должен быть
	// новой попыткой ученика, а не перезаписью истории.
	var existing domain.AnswerAttemptReview
	existingErr := tx.QueryRow(ctx, `
		SELECT id, answer_attempt_id, curator_staff_id, decision, feedback, reviewed_at
		FROM answer_attempt_reviews
		WHERE answer_attempt_id = $1
	`, params.AttemptID).Scan(
		&existing.ID, &existing.AnswerAttemptID, &existing.CuratorStaffID,
		&existing.Decision, &existing.Feedback, &existing.ReviewedAt,
	)
	if existingErr == nil {
		if existing.CuratorStaffID != params.CuratorStaffID ||
			existing.Decision != params.Decision || existing.Feedback != params.Feedback {
			return domain.AnswerAttemptReview{}, ErrConflict
		}
		if err := tx.Commit(ctx); err != nil { return domain.AnswerAttemptReview{}, mapDatabaseError("зафиксировать повторную проверку ответа", err) }
		if params.Decision == "needs_revision" { if err := r.users.CreateCuratorReviewFeedback(ctx,studentID,params.CuratorStaffID,params.AttemptID,params.Feedback); err != nil { return domain.AnswerAttemptReview{}, err } }
		existing.Replayed = true
		return existing, nil
	}
	if !errors.Is(existingErr, pgx.ErrNoRows) {
		return domain.AnswerAttemptReview{}, mapDatabaseError("проверить существующее решение куратора", existingErr)
	}
	if (courseStatus != "in_progress" && courseStatus != "completed") || enrollmentStatus != "completed" || processingStatus != "pending" {
		return domain.AnswerAttemptReview{}, ErrInvalidState
	}

	var latestAttemptID int64
	if err := tx.QueryRow(ctx, `
		SELECT id FROM answer_attempts
		WHERE enrollment_id = $1 AND question_id = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, enrollmentID, questionID).Scan(&latestAttemptID); err != nil {
		return domain.AnswerAttemptReview{}, mapDatabaseError("проверить актуальность попытки", err)
	}
	if latestAttemptID != params.AttemptID {
		return domain.AnswerAttemptReview{}, ErrInvalidState
	}

	var review domain.AnswerAttemptReview
	err = tx.QueryRow(ctx, `
		INSERT INTO answer_attempt_reviews (
		    answer_attempt_id, curator_staff_id, decision, feedback
		)
		VALUES ($1, $2, $3, $4)
		RETURNING id, answer_attempt_id, curator_staff_id, decision, feedback, reviewed_at
	`, params.AttemptID, params.CuratorStaffID, params.Decision, params.Feedback).Scan(
		&review.ID, &review.AnswerAttemptID, &review.CuratorStaffID,
		&review.Decision, &review.Feedback, &review.ReviewedAt,
	)
	if err != nil {
		return domain.AnswerAttemptReview{}, mapDatabaseError("сохранить решение куратора", err)
	}
	if params.Decision == "approved" {
		if err := completeCuratorLessonAndCourseTx(ctx, tx, params.CuratorStaffID, studentID, courseEnrollmentID, enrollmentID, lessonVersionID); err != nil {
			return domain.AnswerAttemptReview{}, err
		}
	}


	if err := tx.Commit(ctx); err != nil { return domain.AnswerAttemptReview{}, mapDatabaseError("зафиксировать решение куратора", err) }
	if params.Decision == "needs_revision" { if err := r.users.CreateCuratorReviewFeedback(ctx,studentID,params.CuratorStaffID,params.AttemptID,params.Feedback); err != nil { return domain.AnswerAttemptReview{}, err } }
	return review, nil
}

func completeCuratorLessonAndCourseTx(
	ctx context.Context,
	tx pgx.Tx,
	curatorStaffID, studentID, courseEnrollmentID, enrollmentID, lessonVersionID int64,
) error {
	var totalQuestions, unapprovedQuestions int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)::INTEGER,
		       count(*) FILTER (
		           WHERE sa.id IS NULL
		              OR latest.id IS NULL
		              OR review.decision IS DISTINCT FROM 'approved'
		       )::INTEGER
		FROM lesson_questions q
		LEFT JOIN student_answers sa
		  ON sa.enrollment_id = $1
		 AND sa.lesson_version_id = $2
		 AND sa.question_id = q.id
		LEFT JOIN LATERAL (
			SELECT aa.id
			FROM answer_attempts aa
			WHERE aa.enrollment_id = $1 AND aa.question_id = q.id
			ORDER BY aa.created_at DESC, aa.id DESC
			LIMIT 1
		) latest ON TRUE
		LEFT JOIN answer_attempt_reviews review
		  ON review.answer_attempt_id = latest.id
		WHERE q.lesson_version_id = $2
	`, enrollmentID, lessonVersionID).Scan(&totalQuestions, &unapprovedQuestions); err != nil {
		return mapDatabaseError("проверить все ответы перед автоматическим завершением урока", err)
	}
	if totalQuestions == 0 || unapprovedQuestions > 0 {
		return nil
	}

	tag, err := tx.Exec(ctx, `
		UPDATE lesson_enrollments
		SET status = 'completed',
		    completed_at = now(),
		    started_at = COALESCE(started_at, now()),
		    last_activity_at = now(),
		    updated_at = now()
		WHERE id = $1 AND student_id = $2
		  AND course_enrollment_id = $3
		  AND status = 'in_progress'
	`, enrollmentID, studentID, courseEnrollmentID)
	if err != nil {
		return mapDatabaseError("автоматически завершить проверенный урок", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvalidState
	}


	courseTag, err := tx.Exec(ctx, `
		UPDATE course_enrollments ce
		SET status = 'completed', completed_at = now(), updated_at = now()
		WHERE ce.id = $1
		  AND ce.student_id = $2
		  AND ce.status = 'in_progress'
		  AND EXISTS (
		      SELECT 1 FROM course_enrollment_lessons cel
		      WHERE cel.course_enrollment_id = ce.id
		  )
		  AND NOT EXISTS (
		      SELECT 1
		      FROM course_enrollment_lessons cel
		      LEFT JOIN lesson_enrollments lesson
		        ON lesson.course_enrollment_id = cel.course_enrollment_id
		       AND lesson.lesson_id = cel.lesson_id
		       AND lesson.lesson_version_id = cel.lesson_version_id
		      WHERE cel.course_enrollment_id = ce.id
		        AND (lesson.id IS NULL OR lesson.status <> 'completed')
		  )
	`, courseEnrollmentID, studentID)
	if err != nil {
		return mapDatabaseError("автоматически завершить курс после последнего урока", err)
	}
	if courseTag.RowsAffected() > 0 {
	
	}
	return nil
}
