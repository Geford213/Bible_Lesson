package repository

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CuratorLearningRepository даёт куратору доступ только к ученикам, закреплённым
// за ним прямо сейчас. Роль и назначение повторно проверяются в каждом запросе.
type CuratorLearningRepository struct {
	pool   *pgxpool.Pool
	runner *platformpostgres.TransactionRunner
}

func NewCuratorLearningRepository(pool *pgxpool.Pool) *CuratorLearningRepository {
	return &CuratorLearningRepository{
		pool: pool, runner: platformpostgres.NewTransactionRunner(pool),
	}
}

// ListReviewQueue возвращает по одной записи на урок с актуальными попытками,
// ожидающими решения. Все текущие попытки агрегируются одним SQL-запросом;
// устаревшие попытки и решения по ним не влияют на очередь.
func (r *CuratorLearningRepository) ListReviewQueue(
	ctx context.Context,
	staffID int64,
) ([]domain.CuratorReviewQueueItem, error) {
	if staffID <= 0 {
		return nil, ErrInvalidInput
	}

	var isAdministrator, isCurator bool
	if err := r.pool.QueryRow(ctx, `
		SELECT
			EXISTS (
				SELECT 1
				FROM staff_accounts actor
				JOIN staff_role_assignments assignment
				  ON assignment.staff_id = actor.id AND assignment.revoked_at IS NULL
				JOIN staff_roles role ON role.id = assignment.role_id
				WHERE actor.id = $1 AND actor.account_status = 'active'
				  AND role.role_code = 'administrator'
			),
			EXISTS (
				SELECT 1
				FROM staff_accounts actor
				JOIN staff_role_assignments assignment
				  ON assignment.staff_id = actor.id AND assignment.revoked_at IS NULL
				JOIN staff_roles role ON role.id = assignment.role_id
				WHERE actor.id = $1 AND actor.account_status = 'active'
				  AND role.role_code = 'curator'
			)
	`, staffID).Scan(&isAdministrator, &isCurator); err != nil {
		return nil, mapDatabaseError("проверить полномочия для очереди проверки", err)
	}
	if !isAdministrator && !isCurator {
		return nil, ErrInvalidState
	}

	rows, err := r.pool.Query(ctx, `
		SELECT student.id,
		       COALESCE(NULLIF(BTRIM(student.staff_label), ''), NULLIF(BTRIM(student.preferred_name), ''), student.display_name),
		       ce.course_id, course.title, ce.id,
		       cel.lesson_id, lesson_version.title,
		       min(latest.created_at) FILTER (
		           WHERE latest.processing_status = 'pending' AND review.id IS NULL
		       ) AS first_submitted_at,
		       count(*) FILTER (
		           WHERE latest.id IS NOT NULL
		             AND latest.processing_status = 'pending'
		             AND review.id IS NULL
		       )::INTEGER AS pending_answers,
		       count(*) FILTER (WHERE review.id IS NOT NULL)::INTEGER AS reviewed_answers,
		       count(question.id)::INTEGER AS total_questions,
		       lesson.status
		FROM staff_accounts actor
		JOIN course_enrollments ce
		  ON ce.mode = 'curator' AND ce.status IN ('in_progress', 'completed')
		JOIN students student ON student.id = ce.student_id
		JOIN courses course ON course.id = ce.course_id
		JOIN student_curator_assignments assignment
		  ON assignment.student_id = ce.student_id
		 AND assignment.curator_staff_id = ce.curator_staff_id
		 AND assignment.status = 'active'
		JOIN staff_accounts assigned_curator
		  ON assigned_curator.id = assignment.curator_staff_id
		 AND assigned_curator.account_status = 'active'
		JOIN course_enrollment_lessons cel
		  ON cel.course_enrollment_id = ce.id
		JOIN lesson_versions lesson_version
		  ON lesson_version.id = cel.lesson_version_id
		 AND lesson_version.lesson_id = cel.lesson_id
		JOIN lesson_enrollments lesson
		  ON lesson.course_enrollment_id = ce.id
		 AND lesson.lesson_id = cel.lesson_id
		 AND lesson.lesson_version_id = cel.lesson_version_id
		JOIN lesson_questions question
		  ON question.lesson_version_id = cel.lesson_version_id
		LEFT JOIN LATERAL (
			SELECT attempt.id, attempt.created_at, attempt.processing_status
			FROM answer_attempts attempt
			WHERE attempt.enrollment_id = lesson.id
			  AND attempt.question_id = question.id
			ORDER BY attempt.created_at DESC, attempt.id DESC
			LIMIT 1
		) latest ON TRUE
		LEFT JOIN answer_attempt_reviews review
		  ON review.answer_attempt_id = latest.id
		WHERE actor.id = $1
		  AND actor.account_status = 'active'
		  AND lesson.status = 'completed'
		  AND EXISTS (
		      SELECT 1
		      FROM staff_role_assignments assigned_curator_role
		      JOIN staff_roles assigned_curator_role_definition
		        ON assigned_curator_role_definition.id = assigned_curator_role.role_id
		      WHERE assigned_curator_role.staff_id = assigned_curator.id
		        AND assigned_curator_role.revoked_at IS NULL
		        AND assigned_curator_role_definition.role_code IN ('curator', 'administrator')
		  )
		  AND ce.curator_staff_id = actor.id
		  AND assignment.curator_staff_id = actor.id
		  AND EXISTS (
		      SELECT 1
		      FROM staff_role_assignments actor_assignment
		      JOIN staff_roles actor_role ON actor_role.id = actor_assignment.role_id
		      WHERE actor_assignment.staff_id = actor.id
		        AND actor_assignment.revoked_at IS NULL
		        AND actor_role.role_code IN ('curator', 'administrator')
		  )
		GROUP BY student.id,
		         COALESCE(NULLIF(BTRIM(student.staff_label), ''), NULLIF(BTRIM(student.preferred_name), ''), student.display_name),
		         ce.course_id, course.title, ce.id, cel.lesson_id, lesson_version.title, lesson.status
		HAVING count(*) FILTER (
		    WHERE latest.id IS NOT NULL
		      AND latest.processing_status = 'pending'
		      AND review.id IS NULL
		) > 0
		ORDER BY first_submitted_at ASC, student.id, ce.id, cel.lesson_id
	`, staffID)
	if err != nil {
		return nil, mapDatabaseError("получить очередь проверки куратора", err)
	}
	defer rows.Close()

	items := make([]domain.CuratorReviewQueueItem, 0)
	for rows.Next() {
		var item domain.CuratorReviewQueueItem
		if err := rows.Scan(
			&item.StudentID, &item.StudentName,
			&item.CourseID, &item.CourseTitle, &item.CourseEnrollmentID,
			&item.LessonID, &item.LessonTitle, &item.FirstSubmittedAt,
			&item.PendingAnswers, &item.ReviewedAnswers,
			&item.TotalQuestions, &item.LessonStatus,
		); err != nil {
			return nil, mapDatabaseError("прочитать задание из очереди проверки", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти очередь проверки куратора", err)
	}
	return items, nil
}

func (r *CuratorLearningRepository) ListCourseLessons(
	ctx context.Context,
	curatorStaffID, studentID, courseEnrollmentID int64,
) (domain.CuratorCourseAccess, error) {
	if curatorStaffID <= 0 || studentID <= 0 || courseEnrollmentID <= 0 {
		return domain.CuratorCourseAccess{}, ErrInvalidInput
	}
	if ctx == nil || r == nil || r.pool == nil || r.runner == nil {
		return domain.CuratorCourseAccess{}, ErrInvalidState
	}
	if platformpostgres.HasTransaction(ctx) {
		return domain.CuratorCourseAccess{}, ErrInvalidState
	}
	if _, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity); studentScoped {
		return domain.CuratorCourseAccess{}, ErrInvalidState
	}
	var result domain.CuratorCourseAccess
	err := withinSystemPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		result = domain.CuratorCourseAccess{}
		value, err := r.listCourseLessonsTx(transactionCtx, executor, curatorStaffID, studentID, courseEnrollmentID)
		if err == nil {
			result = value
		}
		return err
	})
	if err != nil {
		return domain.CuratorCourseAccess{}, err
	}
	return result, nil
}

func (r *CuratorLearningRepository) listCourseLessonsTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	curatorStaffID, studentID, courseEnrollmentID int64,
) (domain.CuratorCourseAccess, error) {
	var err error
	var authorized bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM course_enrollments ce
			JOIN staff_accounts actor
			  ON actor.id = $1 AND actor.account_status = 'active'
			WHERE ce.id = $3 AND ce.student_id = $2
			  AND (
				EXISTS (
					SELECT 1
					FROM staff_role_assignments admin_assignment
					JOIN staff_roles admin_role ON admin_role.id = admin_assignment.role_id
					WHERE admin_assignment.staff_id = actor.id
					  AND admin_assignment.revoked_at IS NULL
					  AND admin_role.role_code = 'administrator'
				)
				OR (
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
			)
		)
	`, curatorStaffID, studentID, courseEnrollmentID).Scan(&authorized); err != nil {
		return domain.CuratorCourseAccess{}, mapDatabaseError("предварительно проверить доступ куратора к курсу", err)
	}
	if !authorized {
		return domain.CuratorCourseAccess{}, ErrNotFound
	}

	// Assignment/transfer paths take the same student row lock before changing
	// student_curator_assignments or course_enrollments. Once acquired, re-run
	// the authorization query and read all course details before releasing it.
	var lockedStudentID int64
	if err := tx.QueryRow(ctx,
		"SELECT id FROM students WHERE id = $1 FOR UPDATE", studentID,
	).Scan(&lockedStudentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CuratorCourseAccess{}, ErrNotFound
		}
		return domain.CuratorCourseAccess{}, mapDatabaseError("заблокировать ученика перед чтением курса куратора", err)
	}

	var result domain.CuratorCourseAccess
	var curatorID pgtype.Int8
	var startedAt, completedAt pgtype.Timestamptz
	err = tx.QueryRow(ctx, `
		SELECT ce.id, ce.student_id, ce.course_id, c.title, ce.run_number,
		       ce.mode, ce.curator_staff_id, ce.status, ce.started_at,
		       ce.completed_at, ce.created_at, ce.updated_at
		FROM course_enrollments ce
		JOIN courses c ON c.id = ce.course_id
		WHERE ce.id = $3 AND ce.student_id = $2
		  AND (
		      ce.mode = 'curator'
		      OR EXISTS (
		          SELECT 1
		          FROM staff_role_assignments admin_assignment
		          JOIN staff_roles admin_role ON admin_role.id = admin_assignment.role_id
		          WHERE admin_assignment.staff_id = $1
		            AND admin_assignment.revoked_at IS NULL
		            AND admin_role.role_code = 'administrator'
		      )
		  )
		  AND EXISTS (
		      SELECT 1
		      FROM staff_accounts actor
		      WHERE actor.id = $1 AND actor.account_status = 'active'
		        AND (
		            EXISTS (
		                SELECT 1
		                FROM staff_role_assignments admin_assignment
		                JOIN staff_roles admin_role ON admin_role.id = admin_assignment.role_id
		                WHERE admin_assignment.staff_id = actor.id
		                  AND admin_assignment.revoked_at IS NULL
		                  AND admin_role.role_code = 'administrator'
		            )
		            OR (
		                ce.curator_staff_id = actor.id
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
		        )
		  )
	`, curatorStaffID, studentID, courseEnrollmentID).Scan(
		&result.Enrollment.ID, &result.Enrollment.StudentID, &result.Enrollment.CourseID,
		&result.Enrollment.CourseTitle, &result.Enrollment.RunNumber, &result.Enrollment.Mode,
		&curatorID, &result.Enrollment.Status, &startedAt, &completedAt,
		&result.Enrollment.CreatedAt, &result.Enrollment.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CuratorCourseAccess{}, ErrNotFound
		}
		return domain.CuratorCourseAccess{}, mapDatabaseError("проверить доступ куратора к курсу", err)
	}
	if curatorID.Valid {
		value := curatorID.Int64
		result.Enrollment.CuratorStaffID = &value
	}
	if startedAt.Valid {
		value := startedAt.Time
		result.Enrollment.StartedAt = &value
	}
	if completedAt.Valid {
		value := completedAt.Time
		result.Enrollment.CompletedAt = &value
	}

	rows, err := tx.Query(ctx, `
		SELECT cel.lesson_id, cel.lesson_version_id, cel.position, lv.title,
		       le.id, COALESCE(le.status, 'not_started'),
		       (SELECT count(*)::INTEGER FROM lesson_questions q
		        WHERE q.lesson_version_id = cel.lesson_version_id),
		       (SELECT count(*)::INTEGER FROM student_answers sa
		        WHERE sa.enrollment_id = le.id AND sa.lesson_version_id = cel.lesson_version_id),
		       (SELECT count(*)::INTEGER
		        FROM lesson_questions q
		        JOIN LATERAL (
		            SELECT aa.id, aa.processing_status
		            FROM answer_attempts aa
		            WHERE aa.enrollment_id = le.id AND aa.question_id = q.id
		            ORDER BY aa.created_at DESC, aa.id DESC
		            LIMIT 1
		        ) latest ON TRUE
		        LEFT JOIN answer_attempt_reviews review ON review.answer_attempt_id = latest.id
		        WHERE q.lesson_version_id = cel.lesson_version_id
		          AND $2 = 'curator'
		          AND le.status = 'completed'
		          AND latest.processing_status = 'pending'
		          AND review.id IS NULL),
		       (SELECT CASE WHEN EXISTS (
		            SELECT 1
		            FROM lesson_questions q
		            JOIN LATERAL (
		                SELECT aa.id
		                FROM answer_attempts aa
		                WHERE aa.enrollment_id = le.id AND aa.question_id = q.id
		                ORDER BY aa.created_at DESC, aa.id DESC
		                LIMIT 1
		            ) latest ON TRUE
		            JOIN answer_attempt_reviews review ON review.answer_attempt_id = latest.id
		            WHERE q.lesson_version_id = cel.lesson_version_id
		              AND $2 = 'curator'
		              AND le.status = 'completed'
		              AND review.decision = 'needs_revision'
		        ) THEN 1 ELSE 0 END),
		       (SELECT count(*)::INTEGER
		        FROM lesson_questions q
		        JOIN LATERAL (
		            SELECT aa.id
		            FROM answer_attempts aa
		            WHERE aa.enrollment_id = le.id AND aa.question_id = q.id
		            ORDER BY aa.created_at DESC, aa.id DESC
		            LIMIT 1
		        ) latest ON TRUE
		        JOIN answer_attempt_reviews review ON review.answer_attempt_id = latest.id
		        WHERE q.lesson_version_id = cel.lesson_version_id
		          AND $2 = 'curator'
		          AND le.status = 'completed'
		          AND review.decision = 'needs_revision')
		FROM course_enrollment_lessons cel
		JOIN lesson_versions lv
		  ON lv.id = cel.lesson_version_id AND lv.lesson_id = cel.lesson_id
		LEFT JOIN lesson_enrollments le
		  ON le.course_enrollment_id = cel.course_enrollment_id
		 AND le.lesson_id = cel.lesson_id
		 AND le.lesson_version_id = cel.lesson_version_id
		WHERE cel.course_enrollment_id = $1
		ORDER BY cel.position, cel.lesson_id
	`, courseEnrollmentID, result.Enrollment.Mode)
	if err != nil {
		return domain.CuratorCourseAccess{}, mapDatabaseError("получить уроки закреплённого курса", err)
	}
	defer rows.Close()
	result.Lessons = make([]domain.CourseEnrollmentLesson, 0)
	for rows.Next() {
		var item domain.CourseEnrollmentLesson
		var enrollmentID pgtype.Int8
		if err := rows.Scan(
			&item.LessonID, &item.LessonVersionID, &item.Position, &item.Title,
			&enrollmentID, &item.Status, &item.TotalQuestions, &item.AnsweredQuestions,
			&item.PendingReviews, &item.NeedsRevision, &item.NeedsRevisionAnswers,
		); err != nil {
			return domain.CuratorCourseAccess{}, mapDatabaseError("прочитать урок закреплённого курса", err)
		}
		if enrollmentID.Valid {
			value := enrollmentID.Int64
			item.EnrollmentID = &value
		}
		result.Lessons = append(result.Lessons, item)
	}
	if err := rows.Err(); err != nil {
		return domain.CuratorCourseAccess{}, mapDatabaseError("обойти уроки закреплённого курса", err)
	}
	return result, nil
}
