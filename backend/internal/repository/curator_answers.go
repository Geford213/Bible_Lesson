package repository

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *CuratorLearningRepository) ListLessonAnswers(
	ctx context.Context,
	curatorStaffID, studentID, courseEnrollmentID, lessonID int64,
) ([]domain.CuratorAnswer, error) {
	if curatorStaffID <= 0 || studentID <= 0 || courseEnrollmentID <= 0 || lessonID <= 0 {
		return nil, ErrInvalidInput
	}
	if ctx == nil || r == nil || r.pool == nil || r.runner == nil {
		return nil, ErrInvalidState
	}
	if platformpostgres.HasTransaction(ctx) {
		return nil, ErrInvalidState
	}
	if _, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity); studentScoped {
		return nil, ErrInvalidState
	}
	var answers []domain.CuratorAnswer
	err := withinSystemPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		answers = nil
		value, err := r.listLessonAnswersTx(transactionCtx, executor, curatorStaffID, studentID, courseEnrollmentID, lessonID)
		if err == nil {
			answers = value
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return answers, nil
}

func (r *CuratorLearningRepository) listLessonAnswersTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	curatorStaffID, studentID, courseEnrollmentID, lessonID int64,
) ([]domain.CuratorAnswer, error) {
	var authorized bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM course_enrollments ce
			JOIN staff_accounts actor ON actor.id = $1 AND actor.account_status = 'active'
			WHERE ce.id = $3 AND ce.student_id = $2
			  AND EXISTS (
			      SELECT 1 FROM course_enrollment_lessons cel
			      WHERE cel.course_enrollment_id = ce.id AND cel.lesson_id = $4
			  )
			  AND (
			      (
			          ce.mode = 'curator'
			          AND ce.curator_staff_id = actor.id
			          AND EXISTS (
			              SELECT 1
			              FROM student_curator_assignments assignment
			              JOIN staff_role_assignments role_assignment
			                ON role_assignment.staff_id = actor.id AND role_assignment.revoked_at IS NULL
			              JOIN staff_roles role
			                ON role.id = role_assignment.role_id AND role.role_code IN ('curator', 'administrator')
			              WHERE assignment.student_id = ce.student_id
			                AND assignment.curator_staff_id = actor.id
			                AND assignment.status = 'active'
			          )
			      )
			      OR (
			          ce.mode = 'ai'
			          AND EXISTS (
			              SELECT 1
			              FROM staff_role_assignments admin_assignment
			              JOIN staff_roles admin_role ON admin_role.id = admin_assignment.role_id
			              WHERE admin_assignment.staff_id = actor.id
			                AND admin_assignment.revoked_at IS NULL
			                AND admin_role.role_code = 'administrator'
			          )
			      )
			  )
		)
	`, curatorStaffID, studentID, courseEnrollmentID, lessonID).Scan(&authorized); err != nil {
		return nil, mapDatabaseError("предварительно проверить доступ к ответам ученика", err)
	}
	if !authorized {
		return nil, ErrNotFound
	}
	var lockedStudentID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM students WHERE id = $1 FOR UPDATE", studentID).Scan(&lockedStudentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, mapDatabaseError("заблокировать ученика перед чтением ответов", err)
	}

	rows, err := tx.Query(ctx, `
		SELECT q.id, q.question_number, q.prompt, q.answer_type, COALESCE(q.expected_answer, ''),
		       COALESCE(correct.correct_options, ARRAY[]::TEXT[]),
		       latest.id, COALESCE(latest.submitted_answer_text, ''),
		       COALESCE(latest.options, ARRAY[]::BIGINT[]),
		       COALESCE(latest.processing_status, ''),
		       review.decision, review.feedback, review.reviewed_at, latest.created_at,
		       reviewer.id, reviewer.display_name,
		       COALESCE(history.attempts, '[]'::jsonb)
		FROM course_enrollments ce
		JOIN course_enrollment_lessons cel
		  ON cel.course_enrollment_id = ce.id AND cel.lesson_id = $4
		JOIN lesson_questions q ON q.lesson_version_id = cel.lesson_version_id
		LEFT JOIN LATERAL (
		    SELECT array_agg(option.option_text ORDER BY option.sort_order) AS correct_options
		    FROM question_options option
		    WHERE option.question_id = q.id AND option.is_correct
		) correct ON TRUE
		LEFT JOIN lesson_enrollments le
		  ON le.course_enrollment_id = ce.id
		 AND le.lesson_id = cel.lesson_id
		 AND le.lesson_version_id = cel.lesson_version_id
		LEFT JOIN LATERAL (
		    SELECT aa.id, aa.submitted_answer_text, aa.processing_status, aa.created_at,
		           COALESCE((
		               SELECT array_agg(option.option_id ORDER BY question_option.sort_order)
		               FROM answer_attempt_options option
		               JOIN question_options question_option
		                 ON question_option.id = option.option_id
		                AND question_option.question_id = option.question_id
		               WHERE option.attempt_id = aa.id
		           ), ARRAY[]::BIGINT[]) AS options
		    FROM answer_attempts aa
		    WHERE aa.enrollment_id = le.id AND aa.question_id = q.id
		    ORDER BY aa.created_at DESC, aa.id DESC
		    LIMIT 1
		) latest ON TRUE
		LEFT JOIN answer_attempt_reviews review ON review.answer_attempt_id = latest.id
		LEFT JOIN staff_accounts reviewer ON reviewer.id = review.curator_staff_id
		LEFT JOIN LATERAL (
		    SELECT COALESCE(
		        jsonb_agg(
		            jsonb_build_object(
		                'id', history_attempt.id,
		                'answer_id', history_attempt.answer_id,
		                'submitted_answer', history_attempt.submitted_answer_text,
		                'selected_option_ids', history_attempt.selected_option_ids,
		                'processing_status', history_attempt.processing_status,
		                'evaluation_result', history_attempt.evaluation_result,
		                'explanation', history_attempt.explanation,
		                'missing_points', history_attempt.missing_points,
		                'provider', history_attempt.provider,
		                'model', history_attempt.model,
		                'duration_ms', history_attempt.duration_ms,
		                'error_code', history_attempt.error_code,
		                'review_decision', history_attempt.review_decision,
		                'review_feedback', history_attempt.review_feedback,
		                'reviewed_at', history_attempt.reviewed_at,
		                'reviewer_staff_id', history_attempt.reviewer_staff_id,
		                'reviewer_display_name', history_attempt.reviewer_display_name,
		                'created_at', history_attempt.created_at,
		                'completed_at', history_attempt.completed_at
		            )
		            ORDER BY history_attempt.created_at DESC, history_attempt.id DESC
		        ),
		        '[]'::jsonb
		    ) AS attempts
		    FROM (
		        SELECT aa.id, aa.answer_id, aa.submitted_answer_text,
		               COALESCE((
		                   SELECT array_agg(option.option_id ORDER BY question_option.sort_order)
		                   FROM answer_attempt_options option
		                   JOIN question_options question_option
		                     ON question_option.id = option.option_id
		                    AND question_option.question_id = option.question_id
		                   WHERE option.attempt_id = aa.id
		               ), ARRAY[]::BIGINT[]) AS selected_option_ids,
		               aa.processing_status, aa.evaluation_result, aa.explanation,
		               aa.missing_points, aa.provider, aa.model, aa.duration_ms,
		               aa.error_code, aa.created_at, aa.completed_at,
		               review.decision AS review_decision, review.feedback AS review_feedback,
		               review.reviewed_at, review.curator_staff_id AS reviewer_staff_id,
		               reviewer.display_name AS reviewer_display_name
		        FROM answer_attempts aa
		        LEFT JOIN answer_attempt_reviews review ON review.answer_attempt_id = aa.id
		        LEFT JOIN staff_accounts reviewer ON reviewer.id = review.curator_staff_id
		        WHERE aa.enrollment_id = le.id AND aa.question_id = q.id
		    ) history_attempt
		) history ON TRUE
		WHERE ce.id = $3 AND ce.student_id = $2
		  AND EXISTS (
		      SELECT 1
		      FROM staff_accounts actor
		      WHERE actor.id = $1 AND actor.account_status = 'active'
		        AND (
		            (
		                ce.mode = 'curator'
		                AND ce.curator_staff_id = actor.id
		                AND EXISTS (
		                    SELECT 1
		                    FROM student_curator_assignments assignment
		                    JOIN staff_role_assignments curator_assignment
		                      ON curator_assignment.staff_id = actor.id
		                     AND curator_assignment.revoked_at IS NULL
		                    JOIN staff_roles curator_role
		                      ON curator_role.id = curator_assignment.role_id
		                     AND curator_role.role_code IN ('curator', 'administrator')
		                    WHERE assignment.student_id = ce.student_id
		                      AND assignment.curator_staff_id = actor.id
		                      AND assignment.status = 'active'
		                )
		            )
		            OR (
		                ce.mode = 'ai'
		                AND EXISTS (
		                    SELECT 1
		                    FROM staff_role_assignments admin_assignment
		                    JOIN staff_roles admin_role ON admin_role.id = admin_assignment.role_id
		                    WHERE admin_assignment.staff_id = actor.id
		                      AND admin_assignment.revoked_at IS NULL
		                      AND admin_role.role_code = 'administrator'
		                )
		            )
		        )
		  )
		ORDER BY q.question_number, q.id
	`, curatorStaffID, studentID, courseEnrollmentID, lessonID)
	if err != nil {
		return nil, mapDatabaseError("получить ответы ученика для куратора", err)
	}
	defer rows.Close()
	answers := make([]domain.CuratorAnswer, 0)
	for rows.Next() {
		var answer domain.CuratorAnswer
		var attemptID, reviewerID pgtype.Int8
		var decision, feedback, reviewerName pgtype.Text
		var reviewedAt, submittedAt pgtype.Timestamptz
		var attemptsJSON []byte
		if err := rows.Scan(
			&answer.QuestionID, &answer.QuestionNumber, &answer.Prompt, &answer.AnswerType,
			&answer.ExpectedAnswer, &answer.CorrectOptions,
			&attemptID, &answer.SubmittedAnswer, &answer.SelectedOptionIDs,
			&answer.ProcessingStatus, &decision, &feedback, &reviewedAt, &submittedAt,
			&reviewerID, &reviewerName, &attemptsJSON,
		); err != nil {
			return nil, mapDatabaseError("прочитать ответ ученика для куратора", err)
		}
		if attemptID.Valid {
			value := attemptID.Int64
			answer.AttemptID = &value
			switch answer.ProcessingStatus {
			case "pending":
				answer.ReviewStatus = "pending_review"
			case "running":
				answer.ReviewStatus = "processing"
			case "failed":
				answer.ReviewStatus = "failed"
			default:
				answer.ReviewStatus = "unreviewed"
			}
		} else {
			answer.ReviewStatus = "not_submitted"
		}
		if decision.Valid {
			value := decision.String
			answer.ReviewDecision = &value
			answer.ReviewStatus = decision.String
		}
		if feedback.Valid {
			value := feedback.String
			answer.ReviewFeedback = &value
		}
		if reviewedAt.Valid {
			value := reviewedAt.Time
			answer.ReviewedAt = &value
		}
		if submittedAt.Valid {
			value := submittedAt.Time
			answer.SubmittedAt = &value
		}
		if reviewerID.Valid {
			value := reviewerID.Int64
			answer.ReviewerStaffID = &value
		}
		if reviewerName.Valid {
			value := reviewerName.String
			answer.ReviewerDisplayName = &value
		}
		answer.Attempts = make([]domain.AnswerAttempt, 0)
		if len(attemptsJSON) > 0 {
			if err := json.Unmarshal(attemptsJSON, &answer.Attempts); err != nil {
				return nil, mapDatabaseError("разобрать историю попыток ответа", err)
			}
		}
		answers = append(answers, answer)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти ответы ученика для куратора", err)
	}
	rows.Close()
	if len(answers) == 0 {
		return nil, ErrNotFound
	}
	return answers, nil
}
