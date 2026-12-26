package repository

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ApproveLesson confirms every current pending answer in one Platform
// transaction. Any answer or audit failure rolls back the complete batch.
func (r *CuratorLearningRepository) ApproveLesson(
	ctx context.Context,
	curatorStaffID, studentID, courseEnrollmentID, lessonID int64,
) (int, error) {
	if curatorStaffID <= 0 || studentID <= 0 || courseEnrollmentID <= 0 || lessonID <= 0 {
		return 0, ErrInvalidInput
	}
	if r == nil || r.runner == nil || ctx == nil {
		return 0, ErrInvalidState
	}
	// Bulk review is a staff/system workflow. Never join a Student Unit of Work
	// or inherit a legacy Student RLS scope: the repository runs on the trusted
	// system pool, which must not silently widen a student-scoped request.
	if _, _, studentTransaction := platformpostgres.StudentTransactionFromContext(ctx); studentTransaction {
		return 0, ErrInvalidState
	}
	if _, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity); studentScoped {
		return 0, ErrInvalidState
	}

	approved := 0
	err := withinPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		// The runner may replay a callback after a deadlock/serialization error.
		// Reset the count for every attempt and publish it only after commit.
		approved = 0
		count, err := r.approveLessonTx(
			transactionCtx, executor, curatorStaffID, studentID, courseEnrollmentID, lessonID,
		)
		if err != nil {
			return err
		}
		approved = count
		return nil
	})
	if err != nil {
		// Do not return a partial count: the entire batch has been rolled back.
		return 0, err
	}
	return approved, nil
}

func (r *CuratorLearningRepository) approveLessonTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	curatorStaffID, studentID, courseEnrollmentID, lessonID int64,
) (int, error) {
	// Check permissions before the student lock to avoid allowing an
	// unauthorized staff member to lock a student by guessing IDs.
	if err := authorizeCuratorLessonApprovalTx(ctx, tx, curatorStaffID, studentID, courseEnrollmentID, lessonID); err != nil {
		return 0, err
	}

	var lockedStudentID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM students WHERE id = $1 FOR UPDATE", studentID).Scan(&lockedStudentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, mapDatabaseError("заблокировать ученика перед массовым принятием ответов", err)
	}
	// Assignment transfers use the same student lock. Re-check RBAC after
	// waiting so an approval cannot proceed under a stale curator assignment.
	if err := authorizeCuratorLessonApprovalTx(ctx, tx, curatorStaffID, studentID, courseEnrollmentID, lessonID); err != nil {
		return 0, err
	}

	rows, err := tx.Query(ctx, `
		SELECT latest.id, latest.processing_status, review.decision
		FROM course_enrollments ce
		JOIN course_enrollment_lessons cel
		  ON cel.course_enrollment_id = ce.id AND cel.lesson_id = $3
		JOIN lesson_questions question ON question.lesson_version_id = cel.lesson_version_id
		LEFT JOIN lesson_enrollments lesson
		  ON lesson.course_enrollment_id = ce.id
		 AND lesson.lesson_id = cel.lesson_id
		 AND lesson.lesson_version_id = cel.lesson_version_id
		LEFT JOIN LATERAL (
		    SELECT attempt.id, attempt.processing_status
		    FROM answer_attempts attempt
		    WHERE attempt.enrollment_id = lesson.id
		      AND attempt.question_id = question.id
		    ORDER BY attempt.created_at DESC, attempt.id DESC
		    LIMIT 1
		) latest ON TRUE
		LEFT JOIN answer_attempt_reviews review ON review.answer_attempt_id = latest.id
		WHERE ce.id = $1 AND ce.student_id = $2 AND ce.mode = 'curator'
		ORDER BY question.question_number, question.id
	`, courseEnrollmentID, studentID, lessonID)
	if err != nil {
		return 0, mapDatabaseError("получить актуальные попытки для массового принятия урока", err)
	}
	attemptIDs := make([]int64, 0)
	questionCount := 0
	for rows.Next() {
		questionCount++
		var attemptID pgtype.Int8
		var processingStatus, decision pgtype.Text
		if err := rows.Scan(&attemptID, &processingStatus, &decision); err != nil {
			rows.Close()
			return 0, mapDatabaseError("прочитать актуальную попытку для массового принятия урока", err)
		}
		if !attemptID.Valid {
			rows.Close()
			return 0, ErrInvalidState
		}
		// Previously approved answers remain approved on a replay. A prior
		// needs_revision decision must not be overwritten by bulk approval.
		if decision.Valid {
			if decision.String == "approved" {
				continue
			}
			rows.Close()
			return 0, ErrInvalidState
		}
		if !processingStatus.Valid || processingStatus.String != "pending" {
			rows.Close()
			return 0, ErrInvalidState
		}
		attemptIDs = append(attemptIDs, attemptID.Int64)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, mapDatabaseError("обойти актуальные попытки для массового принятия урока", err)
	}
	rows.Close()
	if questionCount == 0 {
		return 0, ErrNotFound
	}

	approved := 0
	for _, attemptID := range attemptIDs {
		// reviewAttemptTx uses this exact ambient Executor; it does not open a
		// nested transaction and keeps each review's audit/message writes atomic.
		review, err := r.reviewAttemptTx(ctx, tx, domain.ReviewAnswerAttemptParams{
			CuratorStaffID: curatorStaffID,
			AttemptID:      attemptID,
			Decision:       "approved",
		})
		if err != nil {
			return 0, err
		}
		if !review.Replayed {
			approved++
		}
	}
	return approved, nil
}

func authorizeCuratorLessonApprovalTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	curatorStaffID, studentID, courseEnrollmentID, lessonID int64,
) error {
	var authorized bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM course_enrollments ce
		    JOIN course_enrollment_lessons cel
		      ON cel.course_enrollment_id = ce.id AND cel.lesson_id = $4
		    JOIN staff_accounts actor
		      ON actor.id = $1 AND actor.account_status = 'active'
		    JOIN student_curator_assignments assignment
		      ON assignment.student_id = ce.student_id
		     AND assignment.curator_staff_id = actor.id
		     AND assignment.status = 'active'
		    JOIN staff_role_assignments role_assignment
		      ON role_assignment.staff_id = actor.id AND role_assignment.revoked_at IS NULL
		    JOIN staff_roles role
		      ON role.id = role_assignment.role_id
		     AND role.role_code IN ('curator', 'administrator')
		    WHERE ce.id = $3 AND ce.student_id = $2
		      AND ce.mode = 'curator' AND ce.curator_staff_id = actor.id
		)
	`, curatorStaffID, studentID, courseEnrollmentID, lessonID).Scan(&authorized); err != nil {
		return mapDatabaseError("проверить полномочия для массового принятия урока", err)
	}
	if !authorized {
		return ErrNotFound
	}
	return nil
}
