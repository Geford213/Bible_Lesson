package repository

import (
	"context"
	"fmt"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *DashboardStatisticsRepository) GetStudentProgressSummaries(
	ctx context.Context,
	studentIDs []int64,
) ([]domain.StudentProgressSummary, error) {
	if r == nil || r.pool == nil || len(studentIDs) > 500 {
		return nil, domain.ErrInvalidInput
	}
	if len(studentIDs) == 0 {
		return []domain.StudentProgressSummary{}, nil
	}
	ids := make([]int64, 0, len(studentIDs))
	seen := make(map[int64]struct{}, len(studentIDs))
	for _, id := range studentIDs {
		if id <= 0 {
			return nil, domain.ErrInvalidInput
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}

	rows, err := r.pool.Query(ctx, `
		WITH requested AS (
			SELECT unnest($1::bigint[]) AS student_id
		),
		enrollment_totals AS (
			SELECT
				ce.student_id,
				count(*)::integer AS total_enrollments,
				count(*) FILTER (WHERE ce.status IN ('in_progress', 'awaiting_curator', 'paused'))::integer AS in_progress_enrollments,
				count(*) FILTER (WHERE ce.status = 'completed')::integer AS completed_enrollments,
				max(GREATEST(ce.updated_at, COALESCE(activity.last_activity_at, ce.updated_at))) AS last_learning_activity_at
			FROM course_enrollments ce
			LEFT JOIN LATERAL (
				SELECT max(COALESCE(le.last_activity_at, le.updated_at)) AS last_activity_at
				FROM lesson_enrollments le
				WHERE le.course_enrollment_id = ce.id
			) activity ON TRUE
			WHERE ce.student_id = ANY($1::bigint[])
			GROUP BY ce.student_id
		),
		active_course AS (
			SELECT DISTINCT ON (ce.student_id)
				ce.id, ce.student_id, ce.course_id, course.title,
				ce.mode, ce.status, ce.updated_at
			FROM course_enrollments ce
			JOIN courses course ON course.id = ce.course_id
			WHERE ce.student_id = ANY($1::bigint[])
			  AND ce.status IN ('in_progress', 'awaiting_curator', 'paused')
			ORDER BY ce.student_id,
			         CASE ce.status WHEN 'in_progress' THEN 0 WHEN 'awaiting_curator' THEN 1 ELSE 2 END,
			         ce.updated_at DESC, ce.id DESC
		)
		SELECT
			requested.student_id,
			COALESCE(totals.total_enrollments, 0),
			COALESCE(totals.in_progress_enrollments, 0),
			COALESCE(totals.completed_enrollments, 0),
			totals.last_learning_activity_at,
			active.id,
			active.course_id,
			active.title,
			active.mode,
			active.status,
			COALESCE(progress.total_lessons, 0),
			COALESCE(progress.completed_lessons, 0),
			COALESCE(progress.submitted_answers, 0),
			COALESCE(progress.pending_reviews, 0),
			COALESCE(progress.needs_revision_count, 0),
			COALESCE(progress.needs_revision_answers, 0)
		FROM requested
		LEFT JOIN enrollment_totals totals ON totals.student_id = requested.student_id
		LEFT JOIN active_course active ON active.student_id = requested.student_id
		LEFT JOIN LATERAL (
			SELECT
				count(DISTINCT cel.lesson_id)::integer AS total_lessons,
				count(DISTINCT cel.lesson_id) FILTER (WHERE le.status = 'completed')::integer AS completed_lessons,
				count(DISTINCT latest.id)::integer AS submitted_answers,
				count(DISTINCT latest.id) FILTER (
					WHERE latest.processing_status = 'pending' AND review.id IS NULL
				)::integer AS pending_reviews,
				count(DISTINCT le.id) FILTER (
					WHERE review.decision = 'needs_revision'
				)::integer AS needs_revision_count,
				count(DISTINCT latest.id) FILTER (
					WHERE review.decision = 'needs_revision'
				)::integer AS needs_revision_answers
			FROM course_enrollment_lessons cel
			LEFT JOIN lesson_enrollments le
			  ON le.course_enrollment_id = cel.course_enrollment_id
			 AND le.lesson_id = cel.lesson_id
			 AND le.lesson_version_id = cel.lesson_version_id
			LEFT JOIN lesson_questions question
			  ON question.lesson_version_id = cel.lesson_version_id
			LEFT JOIN LATERAL (
				SELECT attempt.id, attempt.processing_status
				FROM answer_attempts attempt
				WHERE attempt.enrollment_id = le.id
				  AND attempt.question_id = question.id
				ORDER BY attempt.created_at DESC, attempt.id DESC
				LIMIT 1
			) latest ON TRUE
			LEFT JOIN answer_attempt_reviews review
			  ON review.answer_attempt_id = latest.id
			WHERE cel.course_enrollment_id = active.id
		) progress ON TRUE
		ORDER BY requested.student_id
	`, ids)
	if err != nil {
		return nil, mapDatabaseError("load student learning progress summaries", err)
	}
	defer rows.Close()

	result := make([]domain.StudentProgressSummary, 0, len(ids))
	for rows.Next() {
		var item domain.StudentProgressSummary
		var active domain.StudentActiveCourseSummary
		var lastActivity pgtype.Timestamptz
		var activeID, activeCourseID pgtype.Int8
		var activeTitle, activeMode, activeStatus pgtype.Text
		if err := rows.Scan(
			&item.StudentID,
			&item.TotalEnrollments,
			&item.InProgressEnrollments,
			&item.CompletedEnrollments,
			&lastActivity,
			&activeID,
			&activeCourseID,
			&activeTitle,
			&activeMode,
			&activeStatus,
			&active.TotalLessons,
			&active.CompletedLessons,
			&active.SubmittedAnswers,
			&active.PendingReviews,
			&active.NeedsRevision,
			&active.NeedsRevisionAnswers,
		); err != nil {
			return nil, mapDatabaseError("scan student learning progress summary", err)
		}
		if lastActivity.Valid { value := lastActivity.Time; item.LastLearningActivityAt = &value }
		if activeID.Valid {
			if !activeCourseID.Valid || !activeTitle.Valid || !activeMode.Valid || !activeStatus.Valid {
				return nil, fmt.Errorf("%w: incomplete active course summary", domain.ErrInvalidState)
			}
			active.CourseEnrollmentID = activeID.Int64
			active.CourseID = activeCourseID.Int64
			active.CourseTitle = activeTitle.String
			active.Mode = activeMode.String
			active.Status = activeStatus.String
			item.ActiveCourse = &active
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("iterate student learning progress summaries", err)
	}
	if len(result) != len(ids) {
		return nil, domain.ErrInvalidState
	}
	return result, nil
}
