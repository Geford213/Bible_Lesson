package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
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

	if r == nil || r.runner == nil {
		return domain.AnswerAttemptReview{}, ErrInvalidState
	}
	if err := validateStandaloneSystemTransactionContext(ctx); err != nil {
		return domain.AnswerAttemptReview{}, err
	}
	var review domain.AnswerAttemptReview
	if err := withinSystemPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		var err error
		review, err = r.reviewAttemptTx(transactionCtx, executor, params)
		return err
	}); err != nil {
		return domain.AnswerAttemptReview{}, err
	}
	return review, nil
}

func (r *CuratorLearningRepository) reviewAttemptTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	params domain.ReviewAnswerAttemptParams,
) (domain.AnswerAttemptReview, error) {
	// Resolve the attempt without locking first, preserving not-found behavior
	// for nonexistent or legacy non-course attempts.
	var studentID int64
	var storedCourseEnrollmentID pgtype.Int8
	if err := tx.QueryRow(ctx, `
		SELECT le.student_id, le.course_enrollment_id
		FROM answer_attempts aa
		JOIN lesson_enrollments le ON le.id = aa.enrollment_id
		WHERE aa.id = $1
	`, params.AttemptID).Scan(&studentID, &storedCourseEnrollmentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnswerAttemptReview{}, ErrNotFound
		}
		return domain.AnswerAttemptReview{}, mapDatabaseError("найти ученика по попытке ответа", err)
	}
	if !storedCourseEnrollmentID.Valid {
		return domain.AnswerAttemptReview{}, ErrNotFound
	}

	// An unauthorized curator must not be able to lock a student's row by
	// guessing an answer-attempt ID. Check the current assignment first, then
	// lock the student and repeat the authorization query below.
	var preAuthorized bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM answer_attempts aa
			JOIN lesson_enrollments le
			  ON le.id = aa.enrollment_id AND le.lesson_version_id = aa.lesson_version_id
			JOIN course_enrollments ce
			  ON ce.id = le.course_enrollment_id AND ce.student_id = le.student_id
			JOIN student_curator_assignments assignment
			  ON assignment.student_id = le.student_id
			 AND assignment.curator_staff_id = $2
			 AND assignment.status = 'active'
			JOIN staff_accounts staff
			  ON staff.id = assignment.curator_staff_id
			 AND staff.account_status = 'active'
			JOIN staff_role_assignments role_assignment
			  ON role_assignment.staff_id = staff.id AND role_assignment.revoked_at IS NULL
			JOIN staff_roles role
			  ON role.id = role_assignment.role_id AND role.role_code IN ('curator', 'administrator')
			WHERE aa.id = $1
			  AND ce.mode = 'curator'
			  AND ce.curator_staff_id = $2
		)
	`, params.AttemptID, params.CuratorStaffID).Scan(&preAuthorized); err != nil {
		return domain.AnswerAttemptReview{}, mapDatabaseError("предварительно проверить назначение куратора для попытки", err)
	}
	if !preAuthorized {
		return domain.AnswerAttemptReview{}, ErrNotFound
	}
	if err := tx.QueryRow(ctx, "SELECT id FROM students WHERE id = $1 FOR UPDATE", studentID).Scan(&studentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnswerAttemptReview{}, ErrNotFound
		}
		return domain.AnswerAttemptReview{}, mapDatabaseError("заблокировать ученика перед проверкой ответа", err)
	}

	var enrollmentID, questionID, courseEnrollmentID, lessonVersionID int64
	var enrollmentStatus, courseStatus, mode, processingStatus string
	err := tx.QueryRow(ctx, `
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

	var authorized bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM course_enrollments ce
		    JOIN student_curator_assignments assignment
		      ON assignment.student_id = ce.student_id
		     AND assignment.curator_staff_id = $1
		     AND assignment.status = 'active'
		    JOIN staff_accounts staff ON staff.id = assignment.curator_staff_id
		    JOIN staff_role_assignments role_assignment
		      ON role_assignment.staff_id = staff.id AND role_assignment.revoked_at IS NULL
		    JOIN staff_roles role ON role.id = role_assignment.role_id AND role.role_code IN ('curator', 'administrator')
		    WHERE ce.id = $2 AND ce.student_id = $3
		      AND ce.mode = 'curator' AND ce.curator_staff_id = $1
		      AND staff.account_status = 'active'
		)
	`, params.CuratorStaffID, courseEnrollmentID, studentID).Scan(&authorized); err != nil {
		return domain.AnswerAttemptReview{}, mapDatabaseError("проверить закрепление куратора для ответа", err)
	}
	if !authorized {
		return domain.AnswerAttemptReview{}, ErrNotFound
	}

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
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'answer_attempt.curator_review', 'answer_attempt', $2,
		        jsonb_build_object('decision', $3::text, 'student_id', $4::bigint))
	`, params.CuratorStaffID, params.AttemptID, params.Decision, studentID); err != nil {
		return domain.AnswerAttemptReview{}, mapDatabaseError("записать аудит проверки ответа куратором", err)
	}
	if params.Decision == "needs_revision" {
		var conversationID int64
		err := tx.QueryRow(ctx, `
			SELECT id
			FROM conversations
			WHERE student_id = $1
			  AND assigned_curator_staff_id = $2
			  AND status = 'active'
			ORDER BY created_at DESC, id DESC
			LIMIT 1
			FOR UPDATE
		`, studentID, params.CuratorStaffID).Scan(&conversationID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.AnswerAttemptReview{}, ErrInvalidState
		}
		if err != nil {
			return domain.AnswerAttemptReview{}, mapDatabaseError("получить диалог ученика для комментария проверки", err)
		}

		feedbackMessage := "Комментарий координатора к вашему ответу:\n\n" + params.Feedback +
			"\n\nЧтобы обсудить замечание, нажмите кнопку «Написать куратору» под этим сообщением и ответьте в чате. Отправленный урок нельзя изменить — дальнейшие действия согласуйте с координатором."
		if _, err := NewConversationRepository(r.pool).createCuratorMessageTx(
			ctx, tx, params.CuratorStaffID, conversationID, feedbackMessage,
		); err != nil {
			return domain.AnswerAttemptReview{}, err
		}
	}

	return review, nil
}
func completeCuratorLessonAndCourseTx(
	ctx context.Context,
	tx platformpostgres.Executor,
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
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'lesson.completed_after_curator_review', 'lesson_enrollment', $2,
		        jsonb_build_object('course_enrollment_id', $3::bigint))
	`, curatorStaffID, enrollmentID, courseEnrollmentID); err != nil {
		return mapDatabaseError("записать аудит автоматического завершения урока", err)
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
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'course.completed_after_curator_review', 'course_enrollment', $2,
			        jsonb_build_object('completed_by_lesson_enrollment_id', $3::bigint))
		`, curatorStaffID, courseEnrollmentID, enrollmentID); err != nil {
			return mapDatabaseError("записать аудит автоматического завершения курса", err)
		}
	}
	return nil
}
