package repository

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StaffManagementRepository) ListStudentsForStaff(ctx context.Context, actorID int64) ([]domain.AdminStudent, error) {
	if actorID <= 0 {
		return nil, ErrInvalidInput
	}
	var isAdmin, isCurator bool
	if err := r.pool.QueryRow(ctx, `
		SELECT
			EXISTS (
				SELECT 1 FROM staff_role_assignments assignment
				JOIN staff_roles role ON role.id = assignment.role_id
				JOIN staff_accounts actor ON actor.id = assignment.staff_id
				WHERE assignment.staff_id = $1 AND assignment.revoked_at IS NULL
				  AND role.role_code = 'administrator' AND actor.account_status = 'active'
			),
			EXISTS (
				SELECT 1 FROM staff_role_assignments assignment
				JOIN staff_roles role ON role.id = assignment.role_id
				JOIN staff_accounts actor ON actor.id = assignment.staff_id
				WHERE assignment.staff_id = $1 AND assignment.revoked_at IS NULL
				  AND role.role_code = 'curator' AND actor.account_status = 'active'
			)
	`, actorID).Scan(&isAdmin, &isCurator); err != nil {
		return nil, mapDatabaseError("проверить полномочия для списка учеников", err)
	}
	if !isAdmin && !isCurator {
		return nil, ErrInvalidState
	}

	return r.listStudentsForCurrentActor(ctx, actorID)
}

func (r *StaffManagementRepository) listStudentsForCurrentActor(ctx context.Context, actorID int64) ([]domain.AdminStudent, error) {
	if actorID <= 0 {
		return nil, ErrInvalidInput
	}
	rows, err := r.pool.Query(ctx, `
		WITH actor_scope AS (
		    SELECT actor.id,
		           BOOL_OR(role.role_code = 'administrator') AS is_admin,
		           BOOL_OR(role.role_code = 'curator') AS is_curator
		    FROM staff_accounts actor
		    JOIN staff_role_assignments assignment
		      ON assignment.staff_id = actor.id AND assignment.revoked_at IS NULL
		    JOIN staff_roles role ON role.id = assignment.role_id
		    WHERE actor.id = $1 AND actor.account_status = 'active'
		    GROUP BY actor.id
		)
		SELECT student.id, student.telegram_id, student.display_name, student.telegram_username,
		       student.preferred_name, student.staff_label,
		       student.account_status, student.registered_at, student.last_active_at,
		       current_assignment.curator_staff_id, current_assignment.curator_display_name,
		       COALESCE(progress.total_enrollments, 0)::INTEGER,
		       COALESCE(progress.in_progress_enrollments, 0)::INTEGER,
		       COALESCE(progress.completed_enrollments, 0)::INTEGER,
		       progress.last_learning_activity_at,
		       active_course.id, active_course.course_id, active_course.course_title,
		       active_course.mode, active_course.status,
		       active_course.total_lessons, active_course.completed_lessons,
		       active_course.submitted_answers, active_course.pending_reviews,
		       active_course.needs_revision, active_course.needs_revision_answers
		FROM students AS student
		CROSS JOIN actor_scope
		LEFT JOIN LATERAL (
			SELECT assignment.curator_staff_id, curator.display_name AS curator_display_name
			FROM student_curator_assignments assignment
			JOIN staff_accounts curator ON curator.id = assignment.curator_staff_id
			WHERE assignment.student_id = student.id AND assignment.status = 'active'
			ORDER BY assignment.assigned_at DESC, assignment.id DESC
			LIMIT 1
		) AS current_assignment ON TRUE
		LEFT JOIN LATERAL (
			SELECT count(*) AS total_enrollments,
			       count(*) FILTER (WHERE enrollment.status = 'in_progress') AS in_progress_enrollments,
			       count(*) FILTER (WHERE enrollment.status = 'completed') AS completed_enrollments,
			       max(COALESCE(enrollment.last_activity_at, enrollment.updated_at)) AS last_learning_activity_at
			FROM lesson_enrollments enrollment WHERE enrollment.student_id = student.id
		) AS progress ON TRUE
		LEFT JOIN LATERAL (
			SELECT ce.id, ce.course_id, course.title AS course_title, ce.mode, ce.status,
			       count(DISTINCT cel.lesson_id)::INTEGER AS total_lessons,
			       count(DISTINCT cel.lesson_id) FILTER (WHERE lesson.status = 'completed')::INTEGER AS completed_lessons,
			       count(DISTINCT submitted_answer.id)::INTEGER AS submitted_answers,
			       CASE WHEN ce.mode = 'curator'
			            THEN COALESCE(review_totals.pending_reviews, 0)
			            ELSE 0 END::INTEGER AS pending_reviews,
			       CASE WHEN ce.mode = 'curator'
			            THEN COALESCE(review_totals.needs_revision, 0)
			            ELSE 0 END::INTEGER AS needs_revision,
			       CASE WHEN ce.mode = 'curator'
			            THEN COALESCE(review_totals.needs_revision_answers, 0)
			            ELSE 0 END::INTEGER AS needs_revision_answers
			FROM course_enrollments ce
			JOIN courses course ON course.id = ce.course_id
			LEFT JOIN course_enrollment_lessons cel ON cel.course_enrollment_id = ce.id
			LEFT JOIN lesson_enrollments lesson
			  ON lesson.course_enrollment_id = ce.id
			 AND lesson.lesson_id = cel.lesson_id
			 AND lesson.lesson_version_id = cel.lesson_version_id
			LEFT JOIN student_answers submitted_answer
			  ON submitted_answer.enrollment_id = lesson.id
			 AND submitted_answer.lesson_version_id = cel.lesson_version_id
			LEFT JOIN LATERAL (
				SELECT
					count(*) FILTER (
						WHERE review_enrollment.status = 'completed'
						  AND latest_attempt.id IS NOT NULL
						  AND latest_attempt.processing_status = 'pending'
						  AND review.id IS NULL
					)::INTEGER AS pending_reviews,
					count(DISTINCT review_lesson.lesson_id) FILTER (
						WHERE review_enrollment.status = 'completed'
						  AND review.decision = 'needs_revision'
					)::INTEGER AS needs_revision,
					count(*) FILTER (
						WHERE review_enrollment.status = 'completed'
						  AND review.decision = 'needs_revision'
					)::INTEGER AS needs_revision_answers
				FROM course_enrollment_lessons review_lesson
				JOIN lesson_questions question
				  ON question.lesson_version_id = review_lesson.lesson_version_id
				LEFT JOIN lesson_enrollments review_enrollment
				  ON review_enrollment.course_enrollment_id = ce.id
				 AND review_enrollment.lesson_id = review_lesson.lesson_id
				 AND review_enrollment.lesson_version_id = review_lesson.lesson_version_id
				LEFT JOIN LATERAL (
					SELECT attempt.id, attempt.processing_status
					FROM answer_attempts attempt
					WHERE attempt.enrollment_id = review_enrollment.id
					  AND attempt.question_id = question.id
					ORDER BY attempt.created_at DESC, attempt.id DESC
					LIMIT 1
				) latest_attempt ON TRUE
				LEFT JOIN answer_attempt_reviews review
				  ON review.answer_attempt_id = latest_attempt.id
				WHERE review_lesson.course_enrollment_id = ce.id
			) AS review_totals ON TRUE
			WHERE ce.student_id = student.id
			  AND (
			      ce.status IN ('in_progress', 'awaiting_curator', 'paused')
			      OR (
			          ce.status = 'completed'
			          AND ce.mode = 'curator'
			          AND COALESCE(review_totals.pending_reviews, 0) > 0
			      )
			  )
			GROUP BY ce.id, course.title, review_totals.pending_reviews,
			         review_totals.needs_revision, review_totals.needs_revision_answers
			ORDER BY
			    CASE WHEN ce.status = 'completed' THEN 0 ELSE 1 END,
			    ce.updated_at DESC, ce.id DESC
			LIMIT 1
		) AS active_course ON TRUE
		WHERE actor_scope.is_admin
		   OR (actor_scope.is_curator AND current_assignment.curator_staff_id = actor_scope.id)
		ORDER BY student.registered_at DESC, student.id DESC
	`, actorID)
	if err != nil {
		return nil, mapDatabaseError("получить список учеников с прогрессом", err)
	}
	defer rows.Close()

	students := make([]domain.AdminStudent, 0)
	for rows.Next() {
		var student domain.AdminStudent
		var username, preferredName, staffLabel, curatorName pgtype.Text
		var activeCourseTitle, activeCourseMode, activeCourseStatus pgtype.Text
		var lastActiveAt, lastLearningAt pgtype.Timestamptz
		var curatorID, activeCourseEnrollmentID, activeCourseID pgtype.Int8
		var activeCourseTotalLessons, activeCourseCompletedLessons pgtype.Int4
		var activeCourseSubmittedAnswers, activeCoursePendingReviews pgtype.Int4
		var activeCourseNeedsRevision, activeCourseNeedsRevisionAnswers pgtype.Int4
		if err := rows.Scan(
			&student.ID, &student.TelegramID, &student.DisplayName, &username,
			&preferredName, &staffLabel, &student.AccountStatus, &student.RegisteredAt, &lastActiveAt,
			&curatorID, &curatorName, &student.TotalEnrollments,
			&student.InProgressEnrollments, &student.CompletedEnrollments, &lastLearningAt,
			&activeCourseEnrollmentID, &activeCourseID, &activeCourseTitle,
			&activeCourseMode, &activeCourseStatus,
			&activeCourseTotalLessons, &activeCourseCompletedLessons,
			&activeCourseSubmittedAnswers, &activeCoursePendingReviews,
			&activeCourseNeedsRevision, &activeCourseNeedsRevisionAnswers,
		); err != nil {
			return nil, mapDatabaseError("прочитать ученика с прогрессом", err)
		}
		if username.Valid {
			value := username.String
			student.TelegramUsername = &value
		}
		if preferredName.Valid {
			value := preferredName.String
			student.PreferredName = &value
		}
		if staffLabel.Valid {
			value := staffLabel.String
			student.StaffLabel = &value
		}
		if lastActiveAt.Valid {
			value := lastActiveAt.Time
			student.LastActiveAt = &value
		}
		if curatorID.Valid {
			value := curatorID.Int64
			student.CuratorStaffID = &value
		}
		if curatorName.Valid {
			value := curatorName.String
			student.CuratorDisplayName = &value
		}
		if lastLearningAt.Valid {
			value := lastLearningAt.Time
			student.LastLearningActivityAt = &value
		}
		if activeCourseEnrollmentID.Valid {
			student.ActiveCourse = &domain.StudentActiveCourse{
				CourseEnrollmentID:   activeCourseEnrollmentID.Int64,
				CourseID:             activeCourseID.Int64,
				CourseTitle:          activeCourseTitle.String,
				Mode:                 activeCourseMode.String,
				Status:               activeCourseStatus.String,
				TotalLessons:         int(activeCourseTotalLessons.Int32),
				CompletedLessons:     int(activeCourseCompletedLessons.Int32),
				SubmittedAnswers:     int(activeCourseSubmittedAnswers.Int32),
				PendingReviews:       int(activeCoursePendingReviews.Int32),
				NeedsRevision:        int(activeCourseNeedsRevision.Int32),
				NeedsRevisionAnswers: int(activeCourseNeedsRevisionAnswers.Int32),
			}
		}
		students = append(students, student)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти список учеников с прогрессом", err)
	}
	return students, nil
}

// SetStudentLabel stores a staff-facing label without changing the student's Telegram profile.
// Administrators may label any active student; curators may label only their current assignments.
func (r *StaffManagementRepository) SetStudentLabel(ctx context.Context, actorID, studentID int64, label string) error {
	label = strings.TrimSpace(label)
	if actorID <= 0 || studentID <= 0 || !utf8.ValidString(label) ||
		utf8.RuneCountInString(label) > 120 || strings.ContainsAny(label, "\r\n\t") {
		return ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать изменение подписи ученика", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Reject an unassigned curator before taking a lock on an arbitrary
	// student ID. Re-check the same permission after the lock below so label
	// updates remain serialized with curator assignment transfers.
	var preAuthorized bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM staff_accounts actor
			JOIN staff_role_assignments actor_role
			  ON actor_role.staff_id = actor.id AND actor_role.revoked_at IS NULL
			JOIN staff_roles role ON role.id = actor_role.role_id
			WHERE actor.id = $1 AND actor.account_status = 'active'
			  AND (
			    role.role_code = 'administrator'
			    OR (
			      role.role_code = 'curator'
			      AND EXISTS (
			        SELECT 1
			        FROM student_curator_assignments assignment
			        WHERE assignment.student_id = $2
			          AND assignment.curator_staff_id = actor.id
			          AND assignment.status = 'active'
			      )
			    )
			  )
		)
	`, actorID, studentID).Scan(&preAuthorized); err != nil {
		return mapDatabaseError("предварительно проверить доступ к подписи ученика", err)
	}
	if !preAuthorized {
		return ErrNotFound
	}

	var studentStatus string
	err = tx.QueryRow(ctx, "SELECT account_status FROM students WHERE id = $1 FOR UPDATE", studentID).Scan(&studentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("проверить ученика перед изменением подписи", err)
	}
	if studentStatus != "active" {
		return ErrInvalidState
	}

	var allowed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM staff_accounts actor
			JOIN staff_role_assignments actor_role
			  ON actor_role.staff_id = actor.id AND actor_role.revoked_at IS NULL
			JOIN staff_roles role ON role.id = actor_role.role_id
			WHERE actor.id = $1 AND actor.account_status = 'active'
			  AND (
			    role.role_code = 'administrator'
			    OR (
			      role.role_code = 'curator'
			      AND EXISTS (
			        SELECT 1
			        FROM student_curator_assignments assignment
			        WHERE assignment.student_id = $2
			          AND assignment.curator_staff_id = actor.id
			          AND assignment.status = 'active'
			      )
			    )
			  )
		)
	`, actorID, studentID).Scan(&allowed); err != nil {
		return mapDatabaseError("проверить доступ к изменению подписи ученика", err)
	}
	if !allowed {
		return ErrNotFound
	}

	if _, err := tx.Exec(ctx, `
		UPDATE students
		SET staff_label = NULLIF($2, ''), updated_at = now()
		WHERE id = $1
	`, studentID, label); err != nil {
		return mapDatabaseError("сохранить внутреннюю подпись ученика", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'student.staff_label.update', 'student', $2,
		        jsonb_build_object('staff_label_set', $3::boolean))
	`, actorID, studentID, label != ""); err != nil {
		return mapDatabaseError("записать аудит изменения подписи ученика", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать подпись ученика", err)
	}
	return nil
}
