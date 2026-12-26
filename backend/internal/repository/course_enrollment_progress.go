package repository

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type courseEnrollmentQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (r *CourseEnrollmentRepository) GetActiveForStudent(
	ctx context.Context,
	studentID int64,
) (domain.CourseEnrollmentProgress, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return domain.CourseEnrollmentProgress{}, ErrInvalidInput
	}
	return r.getProgress(ctx, r.pool, studentID, 0)
}

func (r *CourseEnrollmentRepository) CourseModePolicy(ctx context.Context, studentID int64) (string, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return "", ErrInvalidInput
	}
	var policy string
	err := r.pool.QueryRow(ctx, `
		SELECT course_mode_policy FROM students WHERE id = $1
	`, studentID).Scan(&policy)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", mapDatabaseError("получить режим приглашения ученика", err)
	}
	if policy != "choice" && policy != "curator_only" {
		return "", domain.ErrInvalidState
	}
	return policy, nil
}

func (r *CourseEnrollmentRepository) GetForStudent(
	ctx context.Context,
	studentID, courseEnrollmentID int64,
) (domain.CourseEnrollmentProgress, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 || courseEnrollmentID <= 0 {
		return domain.CourseEnrollmentProgress{}, ErrInvalidInput
	}
	return r.getProgress(ctx, r.pool, studentID, courseEnrollmentID)
}

func (r *CourseEnrollmentRepository) getProgress(
	ctx context.Context,
	q courseEnrollmentQuerier,
	studentID, courseEnrollmentID int64,
) (domain.CourseEnrollmentProgress, error) {
	var progress domain.CourseEnrollmentProgress
	var curatorID pgtype.Int8
	var startedAt, completedAt pgtype.Timestamptz
	err := q.QueryRow(ctx, `
		SELECT ce.id, ce.student_id, ce.course_id, c.title, ce.run_number,
		       ce.mode, ce.curator_staff_id, ce.status, ce.started_at,
		       ce.completed_at, ce.created_at, ce.updated_at,
		       count(cel.lesson_id)::INTEGER,
		       count(cel.lesson_id) FILTER (WHERE le.status = 'completed')::INTEGER
		FROM course_enrollments ce
		JOIN courses c ON c.id = ce.course_id
		LEFT JOIN course_enrollment_lessons cel ON cel.course_enrollment_id = ce.id
		LEFT JOIN lesson_enrollments le
		  ON le.course_enrollment_id = ce.id
		 AND le.lesson_id = cel.lesson_id
		 AND le.lesson_version_id = cel.lesson_version_id
		WHERE ce.student_id = $1
		  AND ($2::bigint = 0 OR ce.id = $2)
		  AND ($2::bigint <> 0 OR ce.status IN ('in_progress', 'awaiting_curator', 'paused'))
		GROUP BY ce.id, c.title
		ORDER BY ce.updated_at DESC, ce.id DESC
		LIMIT 1
	`, studentID, courseEnrollmentID).Scan(
		&progress.Enrollment.ID,
		&progress.Enrollment.StudentID,
		&progress.Enrollment.CourseID,
		&progress.Enrollment.CourseTitle,
		&progress.Enrollment.RunNumber,
		&progress.Enrollment.Mode,
		&curatorID,
		&progress.Enrollment.Status,
		&startedAt,
		&completedAt,
		&progress.Enrollment.CreatedAt,
		&progress.Enrollment.UpdatedAt,
		&progress.TotalLessons,
		&progress.CompletedLessons,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CourseEnrollmentProgress{}, ErrNotFound
		}
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("получить прогресс курса", err)
	}
	if curatorID.Valid {
		value := curatorID.Int64
		progress.Enrollment.CuratorStaffID = &value
	}
	if startedAt.Valid {
		value := startedAt.Time
		progress.Enrollment.StartedAt = &value
	}
	if completedAt.Valid {
		value := completedAt.Time
		progress.Enrollment.CompletedAt = &value
	}
	progress.RemainingLessons = progress.TotalLessons - progress.CompletedLessons
	progress.IsComplete = progress.Enrollment.Status == "completed"
	return progress, nil
}

func (r *CourseEnrollmentRepository) GetLessonForRun(
	ctx context.Context,
	studentID, courseEnrollmentID, lessonID int64,
) (domain.Lesson, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 || courseEnrollmentID <= 0 || lessonID <= 0 {
		return domain.Lesson{}, ErrInvalidInput
	}
	var lesson domain.Lesson
	var description pgtype.Text
	var publishedAt pgtype.Timestamptz
	err := r.pool.QueryRow(ctx, `
		SELECT c.id, c.title, cel.position, l.id, lv.id, lv.version_number,
		       lv.title, lv.description, lv.published_at,
		       (SELECT count(*)::INTEGER FROM lesson_questions q WHERE q.lesson_version_id = lv.id)
		FROM course_enrollments ce
		JOIN courses c ON c.id = ce.course_id
		JOIN course_enrollment_lessons cel ON cel.course_enrollment_id = ce.id
		JOIN lessons l ON l.id = cel.lesson_id
		JOIN lesson_versions lv ON lv.id = cel.lesson_version_id AND lv.lesson_id = l.id
		WHERE ce.id = $1 AND ce.student_id = $2
		  AND ce.status IN ('in_progress', 'awaiting_curator')
		  AND cel.lesson_id = $3
	`, courseEnrollmentID, studentID, lessonID).Scan(
		&lesson.CourseID, &lesson.CourseTitle, &lesson.Position, &lesson.ID,
		&lesson.LessonVersionID, &lesson.VersionNumber, &lesson.Title,
		&description, &publishedAt, &lesson.QuestionCount,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Lesson{}, ErrNotFound
		}
		return domain.Lesson{}, mapDatabaseError("получить урок из зафиксированного состава курса", err)
	}
	if description.Valid {
		value := description.String
		lesson.Description = &value
	}
	if publishedAt.Valid {
		value := publishedAt.Time
		lesson.PublishedAt = &value
	}
	return lesson, nil
}

func (r *CourseEnrollmentRepository) ListLessons(
	ctx context.Context,
	studentID, courseEnrollmentID int64,
) ([]domain.CourseEnrollmentLesson, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 || courseEnrollmentID <= 0 {
		return nil, ErrInvalidInput
	}
	rows, err := r.pool.Query(ctx, `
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
		          AND ce.mode = 'curator'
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
		              AND ce.mode = 'curator'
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
		          AND ce.mode = 'curator'
		          AND le.status = 'completed'
		          AND review.decision = 'needs_revision')
		FROM course_enrollments ce
		JOIN course_enrollment_lessons cel ON cel.course_enrollment_id = ce.id
		JOIN lesson_versions lv ON lv.id = cel.lesson_version_id AND lv.lesson_id = cel.lesson_id
		LEFT JOIN lesson_enrollments le
		  ON le.course_enrollment_id = ce.id
		 AND le.lesson_id = cel.lesson_id
		 AND le.lesson_version_id = cel.lesson_version_id
		WHERE ce.id = $1 AND ce.student_id = $2
		ORDER BY cel.position, cel.lesson_id
	`, courseEnrollmentID, studentID)
	if err != nil {
		return nil, mapDatabaseError("получить обязательные уроки курса", err)
	}
	defer rows.Close()
	lessons := make([]domain.CourseEnrollmentLesson, 0)
	for rows.Next() {
		var lesson domain.CourseEnrollmentLesson
		var enrollmentID pgtype.Int8
		if err := rows.Scan(
			&lesson.LessonID, &lesson.LessonVersionID, &lesson.Position, &lesson.Title,
			&enrollmentID, &lesson.Status, &lesson.TotalQuestions, &lesson.AnsweredQuestions,
			&lesson.PendingReviews, &lesson.NeedsRevision, &lesson.NeedsRevisionAnswers,
		); err != nil {
			return nil, mapDatabaseError("прочитать обязательный урок курса", err)
		}
		if enrollmentID.Valid {
			value := enrollmentID.Int64
			lesson.EnrollmentID = &value
		}
		lessons = append(lessons, lesson)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти обязательные уроки курса", err)
	}
	return lessons, nil
}

func currentActiveCuratorTx(ctx context.Context, tx platformpostgres.Executor, studentID int64) (int64, error) {
	var curatorID int64
	err := tx.QueryRow(ctx, `
		SELECT assignment.curator_staff_id
		FROM student_curator_assignments assignment
		JOIN staff_accounts curator ON curator.id = assignment.curator_staff_id
		JOIN staff_role_assignments role_assignment
		  ON role_assignment.staff_id = curator.id AND role_assignment.revoked_at IS NULL
		JOIN staff_roles role
		  ON role.id = role_assignment.role_id AND role.role_code IN ('curator', 'administrator')
		WHERE assignment.student_id = $1
		  AND assignment.status = 'active'
		  AND curator.account_status = 'active'
		ORDER BY assignment.assigned_at DESC, assignment.id DESC
		LIMIT 1
		FOR UPDATE OF assignment, curator
	`, studentID).Scan(&curatorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNoCurator
	}
	if err != nil {
		return 0, mapDatabaseError("получить назначенного активного куратора", err)
	}
	return curatorID, nil
}

func scanCourseEnrollment(row pgx.Row) (domain.CourseEnrollment, error) {
	var enrollment domain.CourseEnrollment
	var curatorID pgtype.Int8
	var startedAt, completedAt pgtype.Timestamptz
	err := row.Scan(
		&enrollment.ID, &enrollment.StudentID, &enrollment.CourseID,
		&enrollment.CourseTitle, &enrollment.RunNumber, &enrollment.Mode,
		&curatorID, &enrollment.Status, &startedAt, &completedAt,
		&enrollment.CreatedAt, &enrollment.UpdatedAt,
	)
	if err != nil {
		return domain.CourseEnrollment{}, err
	}
	if curatorID.Valid {
		value := curatorID.Int64
		enrollment.CuratorStaffID = &value
	}
	if startedAt.Valid {
		value := startedAt.Time
		enrollment.StartedAt = &value
	}
	if completedAt.Valid {
		value := completedAt.Time
		enrollment.CompletedAt = &value
	}
	return enrollment, nil
}
