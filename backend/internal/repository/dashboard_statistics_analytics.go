package repository

import (
	"context"
	"math"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const dashboardRegistrationSeriesQuery = `
WITH actor_scope AS (
    SELECT actor.id,
           BOOL_OR(role.role_code = 'administrator') AS is_admin,
           BOOL_OR(role.role_code = 'curator') AS is_curator
    FROM staff_accounts actor
    JOIN staff_role_assignments assignment
      ON assignment.staff_id = actor.id
     AND assignment.revoked_at IS NULL
    JOIN staff_roles role ON role.id = assignment.role_id
    WHERE actor.id = $1
      AND actor.account_status = 'active'
    GROUP BY actor.id
),
local_clock AS (
    SELECT $2::timestamptz AT TIME ZONE $3::text AS local_now
),
calendar AS (
    SELECT date_trunc('day', local_now) AS today_start,
           date_trunc('week', local_now) AS week_start,
           date_trunc('month', local_now) AS month_start,
           date_trunc('year', local_now) AS year_start
    FROM local_clock
),
bucket_definitions AS (
    SELECT
        'day'::text AS period_key,
        bucket.bucket_index,
        lpad((bucket.bucket_index * 4)::text, 2, '0') AS bucket_key,
        lpad((bucket.bucket_index * 4)::text, 2, '0') AS bucket_label,
        format(
            '%s:00–%s:00',
            lpad((bucket.bucket_index * 4)::text, 2, '0'),
            lpad(((bucket.bucket_index + 1) * 4)::text, 2, '0')
        ) AS bucket_title,
        calendar.today_start + make_interval(hours => bucket.bucket_index * 4) AS local_start,
        calendar.today_start + make_interval(hours => (bucket.bucket_index + 1) * 4) AS local_end
    FROM calendar
    CROSS JOIN generate_series(0, 5) AS bucket(bucket_index)
    UNION ALL
    SELECT
        'week',
        bucket.bucket_index,
        bucket.bucket_key,
        bucket.bucket_label,
        bucket.bucket_title,
        calendar.week_start + make_interval(days => bucket.bucket_index),
        calendar.week_start + make_interval(days => bucket.bucket_index + 1)
    FROM calendar
    CROSS JOIN (VALUES
        (0, 'mon', 'Пн', 'Понедельник'),
        (1, 'tue', 'Вт', 'Вторник'),
        (2, 'wed', 'Ср', 'Среда'),
        (3, 'thu', 'Чт', 'Четверг'),
        (4, 'fri', 'Пт', 'Пятница'),
        (5, 'sat', 'Сб', 'Суббота'),
        (6, 'sun', 'Вс', 'Воскресенье')
    ) AS bucket(bucket_index, bucket_key, bucket_label, bucket_title)
    UNION ALL
    SELECT
        'month',
        bucket.bucket_index,
        bucket.bucket_key,
        bucket.bucket_label,
        bucket.bucket_title,
        calendar.month_start + make_interval(days => bucket.start_day_offset),
        CASE
            WHEN bucket.bucket_index = 4 THEN calendar.month_start + interval '1 month'
            ELSE calendar.month_start + make_interval(days => bucket.end_day_offset)
        END
    FROM calendar
    CROSS JOIN (VALUES
        (0, '1-7', '1–7', '1–7 числа месяца', 0, 7),
        (1, '8-14', '8–14', '8–14 числа месяца', 7, 14),
        (2, '15-21', '15–21', '15–21 числа месяца', 14, 21),
        (3, '22-28', '22–28', '22–28 числа месяца', 21, 28),
        (4, '29-31', '29–31', '29–31 числа месяца', 28, 31)
    ) AS bucket(bucket_index, bucket_key, bucket_label, bucket_title, start_day_offset, end_day_offset)
    UNION ALL
    SELECT
        'year',
        bucket.bucket_index,
        to_char(calendar.year_start + make_interval(months => bucket.bucket_index), 'YYYY-MM'),
        bucket.bucket_label,
        bucket.bucket_title,
        calendar.year_start + make_interval(months => bucket.bucket_index),
        calendar.year_start + make_interval(months => bucket.bucket_index + 1)
    FROM calendar
    CROSS JOIN (VALUES
        (0, 'Янв', 'Январь'),
        (1, 'Фев', 'Февраль'),
        (2, 'Мар', 'Март'),
        (3, 'Апр', 'Апрель'),
        (4, 'Май', 'Май'),
        (5, 'Июн', 'Июнь'),
        (6, 'Июл', 'Июль'),
        (7, 'Авг', 'Август'),
        (8, 'Сен', 'Сентябрь'),
        (9, 'Окт', 'Октябрь'),
        (10, 'Ноя', 'Ноябрь'),
        (11, 'Дек', 'Декабрь')
    ) AS bucket(bucket_index, bucket_label, bucket_title)
),
visible_students AS MATERIALIZED (
    SELECT student.id, student.registered_at
    FROM students student
    CROSS JOIN actor_scope
    WHERE actor_scope.is_admin
       OR (
           actor_scope.is_curator
           AND EXISTS (
               SELECT 1
               FROM student_curator_assignments assignment
               WHERE assignment.student_id = student.id
                 AND assignment.curator_staff_id = actor_scope.id
                 AND assignment.status = 'active'
           )
       )
)
SELECT bucket.period_key,
       bucket.bucket_key,
       bucket.bucket_label,
       bucket.bucket_title,
       count(student.id)::bigint
FROM bucket_definitions bucket
LEFT JOIN visible_students student
  ON student.registered_at >= bucket.local_start AT TIME ZONE $3::text
 AND student.registered_at < bucket.local_end AT TIME ZONE $3::text
 AND student.registered_at <= $2::timestamptz
GROUP BY bucket.period_key, bucket.bucket_index, bucket.bucket_key,
         bucket.bucket_label, bucket.bucket_title
ORDER BY CASE bucket.period_key
             WHEN 'day' THEN 1
             WHEN 'week' THEN 2
             WHEN 'month' THEN 3
             WHEN 'year' THEN 4
         END,
         bucket.bucket_index
`

const dashboardLearningAnalyticsQuery = `
WITH actor_scope AS (
    SELECT actor.id,
           BOOL_OR(role.role_code = 'administrator') AS is_admin,
           BOOL_OR(role.role_code = 'curator') AS is_curator
    FROM staff_accounts actor
    JOIN staff_role_assignments assignment
      ON assignment.staff_id = actor.id
     AND assignment.revoked_at IS NULL
    JOIN staff_roles role ON role.id = assignment.role_id
    WHERE actor.id = $1
      AND actor.account_status = 'active'
    GROUP BY actor.id
),
visible_students AS (
    SELECT student.id,
           current_assignment.curator_staff_id
    FROM students student
    CROSS JOIN actor_scope
    LEFT JOIN LATERAL (
        SELECT assignment.curator_staff_id
        FROM student_curator_assignments assignment
        WHERE assignment.student_id = student.id
          AND assignment.status = 'active'
        ORDER BY assignment.assigned_at DESC, assignment.id DESC
        LIMIT 1
    ) AS current_assignment ON TRUE
    WHERE actor_scope.is_admin
       OR (
           actor_scope.is_curator
           AND current_assignment.curator_staff_id = actor_scope.id
       )
),
participant_summary AS (
    SELECT count(*)::bigint AS total_students,
           count(*) FILTER (WHERE curator_staff_id IS NOT NULL)::bigint AS assigned_students,
           count(*) FILTER (WHERE curator_staff_id IS NULL)::bigint AS unassigned_students
    FROM visible_students
),
lesson_activity AS (
    SELECT count(DISTINCT enrollment.student_id)
               FILTER (WHERE enrollment.status = 'in_progress')::bigint AS active_lesson_participants,
           count(DISTINCT enrollment.student_id)
               FILTER (WHERE enrollment.status = 'completed')::bigint AS completed_lesson_participants
    FROM lesson_enrollments enrollment
    JOIN visible_students student ON student.id = enrollment.student_id
),
completed_course_activity AS (
    SELECT count(DISTINCT enrollment.student_id)::bigint AS completed_course_participants
    FROM course_enrollments enrollment
    JOIN visible_students student ON student.id = enrollment.student_id
    WHERE enrollment.status = 'completed'
),
eligible_course_runs AS (
    SELECT enrollment.id,
           enrollment.student_id,
           enrollment.course_id,
           enrollment.mode,
           enrollment.status,
           enrollment.updated_at
    FROM course_enrollments enrollment
    JOIN visible_students student ON student.id = enrollment.student_id
    WHERE enrollment.status IN ('awaiting_curator', 'in_progress', 'paused')
       OR (
           enrollment.status = 'completed'
           AND enrollment.mode = 'curator'
           AND EXISTS (
               SELECT 1
               FROM course_enrollment_lessons curriculum
               JOIN lesson_enrollments lesson
                 ON lesson.course_enrollment_id = curriculum.course_enrollment_id
                AND lesson.lesson_id = curriculum.lesson_id
                AND lesson.lesson_version_id = curriculum.lesson_version_id
               JOIN lesson_questions question
                 ON question.lesson_version_id = curriculum.lesson_version_id
               JOIN LATERAL (
                   SELECT attempt.id, attempt.processing_status
                   FROM answer_attempts attempt
                   WHERE attempt.enrollment_id = lesson.id
                     AND attempt.question_id = question.id
                   ORDER BY attempt.created_at DESC, attempt.id DESC
                   LIMIT 1
               ) latest_attempt ON TRUE
               LEFT JOIN answer_attempt_reviews review
                 ON review.answer_attempt_id = latest_attempt.id
               WHERE curriculum.course_enrollment_id = enrollment.id
                 AND lesson.status = 'completed'
                 AND latest_attempt.processing_status = 'pending'
                 AND review.id IS NULL
           )
       )
),
ranked_course_runs AS (
    SELECT eligible.*,
           row_number() OVER (
               PARTITION BY eligible.student_id
               ORDER BY
                   CASE WHEN eligible.status = 'completed' THEN 0 ELSE 1 END,
                   eligible.updated_at DESC,
                   eligible.id DESC
           ) AS student_course_rank
    FROM eligible_course_runs eligible
),
selected_course_runs AS (
    SELECT id, student_id, course_id, mode
    FROM ranked_course_runs
    WHERE student_course_rank = 1
),
course_rollup AS (
    SELECT selected.course_id,
           course.title AS course_title,
           count(DISTINCT selected.student_id)::bigint AS participants,
           count(curriculum.lesson_id)::bigint AS total_lessons,
           count(curriculum.lesson_id)
               FILTER (WHERE lesson.status = 'completed')::bigint AS completed_lessons
    FROM selected_course_runs selected
    JOIN courses course ON course.id = selected.course_id
    JOIN course_enrollment_lessons curriculum
      ON curriculum.course_enrollment_id = selected.id
    LEFT JOIN lesson_enrollments lesson
      ON lesson.course_enrollment_id = selected.id
     AND lesson.lesson_id = curriculum.lesson_id
     AND lesson.lesson_version_id = curriculum.lesson_version_id
    GROUP BY selected.course_id, course.title
),
course_summary AS (
    SELECT count(*)::bigint AS courses,
           COALESCE(sum(participants), 0)::bigint AS participants,
           COALESCE(sum(total_lessons), 0)::bigint AS total_lessons,
           COALESCE(sum(completed_lessons), 0)::bigint AS completed_lessons
    FROM course_rollup
),
course_modes AS (
    SELECT count(*) FILTER (WHERE mode = 'ai')::bigint AS ai_course_runs,
           count(*) FILTER (WHERE mode = 'curator')::bigint AS curator_course_runs
    FROM selected_course_runs
)
SELECT participant_summary.total_students,
       participant_summary.assigned_students,
       participant_summary.unassigned_students,
       lesson_activity.active_lesson_participants,
       lesson_activity.completed_lesson_participants,
       completed_course_activity.completed_course_participants,
       course_modes.ai_course_runs,
       course_modes.curator_course_runs,
       course_summary.participants,
       course_summary.courses,
       course_summary.total_lessons,
       course_summary.completed_lessons,
       course_rollup.course_id,
       course_rollup.course_title,
       course_rollup.participants,
       course_rollup.total_lessons,
       course_rollup.completed_lessons
FROM participant_summary
CROSS JOIN lesson_activity
CROSS JOIN completed_course_activity
CROSS JOIN course_modes
CROSS JOIN course_summary
LEFT JOIN course_rollup ON TRUE
ORDER BY course_rollup.course_title NULLS LAST, course_rollup.course_id NULLS LAST
`


const dashboardLessonCompletionSeriesQuery = `
WITH actor_scope AS (
    SELECT actor.id,
           BOOL_OR(role.role_code = 'administrator') AS is_admin,
           BOOL_OR(role.role_code = 'curator') AS is_curator
    FROM staff_accounts actor
    JOIN staff_role_assignments assignment
      ON assignment.staff_id = actor.id
     AND assignment.revoked_at IS NULL
    JOIN staff_roles role ON role.id = assignment.role_id
    WHERE actor.id = $1
      AND actor.account_status = 'active'
    GROUP BY actor.id
),
local_clock AS (
    SELECT $2::timestamptz AT TIME ZONE $3::text AS local_now
),
calendar AS (
    SELECT date_trunc('day', local_now) AS today_start
    FROM local_clock
),
bucket_definitions AS (
    SELECT
        bucket.days_ago,
        calendar.today_start - make_interval(days => bucket.days_ago) AS local_start
    FROM calendar
    CROSS JOIN generate_series(13, 0, -1) AS bucket(days_ago)
),
visible_students AS MATERIALIZED (
    SELECT student.id
    FROM students student
    CROSS JOIN actor_scope
    WHERE actor_scope.is_admin
       OR (
           actor_scope.is_curator
           AND EXISTS (
               SELECT 1
               FROM student_curator_assignments assignment
               WHERE assignment.student_id = student.id
                 AND assignment.curator_staff_id = actor_scope.id
                 AND assignment.status = 'active'
           )
       )
),
completed_lesson_counts AS (
    SELECT (enrollment.completed_at AT TIME ZONE $3::text)::date AS local_day,
           count(*)::bigint AS completed_lessons
    FROM lesson_enrollments enrollment
    JOIN visible_students student ON student.id = enrollment.student_id
    CROSS JOIN calendar
    WHERE enrollment.status = 'completed'
      AND enrollment.completed_at >= (calendar.today_start - interval '13 days') AT TIME ZONE $3::text
      AND enrollment.completed_at < (calendar.today_start + interval '1 day') AT TIME ZONE $3::text
      AND enrollment.completed_at <= $2::timestamptz
    GROUP BY (enrollment.completed_at AT TIME ZONE $3::text)::date
)
SELECT to_char(bucket.local_start, 'YYYY-MM-DD'),
       to_char(bucket.local_start, 'DD.MM'),
       to_char(bucket.local_start, 'DD.MM.YYYY'),
       COALESCE(completed.completed_lessons, 0)::bigint
FROM bucket_definitions bucket
LEFT JOIN completed_lesson_counts completed
  ON completed.local_day = bucket.local_start::date
ORDER BY bucket.days_ago DESC
`

const dashboardCuratorPerformanceQuery = `
WITH actor_scope AS (
    SELECT actor.id,
           BOOL_OR(role.role_code = 'administrator') AS is_admin
    FROM staff_accounts actor
    JOIN staff_role_assignments assignment
      ON assignment.staff_id = actor.id
     AND assignment.revoked_at IS NULL
    JOIN staff_roles role ON role.id = assignment.role_id
    WHERE actor.id = $1
      AND actor.account_status = 'active'
    GROUP BY actor.id
),
active_curators AS (
    SELECT DISTINCT staff.id, staff.display_name
    FROM staff_accounts staff
    JOIN staff_role_assignments assignment
      ON assignment.staff_id = staff.id
     AND assignment.revoked_at IS NULL
    JOIN staff_roles role
      ON role.id = assignment.role_id
     AND role.role_code = 'curator'
    WHERE staff.account_status = 'active'
),
active_student_totals AS (
    SELECT assignment.curator_staff_id,
           count(DISTINCT assignment.student_id)::bigint AS active_students
    FROM student_curator_assignments assignment
    JOIN students student ON student.id = assignment.student_id
    WHERE assignment.status = 'active'
      AND student.account_status = 'active'
    GROUP BY assignment.curator_staff_id
),
review_totals AS (
    SELECT review.curator_staff_id,
           count(*)::bigint AS reviews_last_30_days,
           count(*) FILTER (WHERE review.decision = 'approved')::bigint AS approved_reviews_last_30_days,
           count(*) FILTER (WHERE review.decision = 'needs_revision')::bigint AS revision_requests_last_30_days,
           percentile_cont(0.5) WITHIN GROUP (
               ORDER BY EXTRACT(EPOCH FROM (review.reviewed_at - attempt.created_at))::double precision / 3600
           ) FILTER (WHERE review.reviewed_at >= attempt.created_at) AS median_review_hours_last_30_days
    FROM answer_attempt_reviews review
    JOIN answer_attempts attempt ON attempt.id = review.answer_attempt_id
    WHERE review.reviewed_at >= $2::timestamptz - interval '30 days'
      AND review.reviewed_at <= $2::timestamptz
    GROUP BY review.curator_staff_id
)
SELECT curator.id,
       curator.display_name,
       COALESCE(assignments.active_students, 0)::bigint,
       COALESCE(reviews.reviews_last_30_days, 0)::bigint,
       COALESCE(reviews.approved_reviews_last_30_days, 0)::bigint,
       COALESCE(reviews.revision_requests_last_30_days, 0)::bigint,
       reviews.median_review_hours_last_30_days
FROM actor_scope
CROSS JOIN active_curators curator
LEFT JOIN active_student_totals assignments ON assignments.curator_staff_id = curator.id
LEFT JOIN review_totals reviews ON reviews.curator_staff_id = curator.id
WHERE actor_scope.is_admin
ORDER BY COALESCE(assignments.active_students, 0) DESC,
         COALESCE(reviews.reviews_last_30_days, 0) DESC,
         curator.display_name,
         curator.id
`


type dashboardDistributionValue struct {
	key   string
	label string
	count int64
}

func dashboardPercentage(count, total int64) float64 {
	if total <= 0 || count <= 0 {
		return 0
	}
	percentage := math.Round(float64(count)*1000/float64(total)) / 10
	if percentage > 100 {
		return 100
	}
	return percentage
}

func dashboardProgressPercentage(completed, total int64) int {
	if total <= 0 || completed <= 0 {
		return 0
	}
	percentage := int(math.Round(float64(completed) * 100 / float64(total)))
	if percentage > 100 {
		return 100
	}
	return percentage
}

func dashboardDistribution(total int64, values ...dashboardDistributionValue) []domain.DashboardDistributionItem {
	items := make([]domain.DashboardDistributionItem, 0, len(values))
	for _, value := range values {
		items = append(items, domain.DashboardDistributionItem{
			Key:        value.key,
			Label:      value.label,
			Count:      value.count,
			Percentage: dashboardPercentage(value.count, total),
		})
	}
	return items
}

func (r *StaffManagementRepository) loadDashboardRegistrationSeries(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
	now time.Time,
	timezone string,
	series *domain.DashboardRegistrationSeries,
) error {
	rows, err := tx.Query(ctx, dashboardRegistrationSeriesQuery, actorID, now, timezone)
	if err != nil {
		return mapDatabaseError("получить временные ряды регистраций", err)
	}
	defer rows.Close()

	series.Day = make([]domain.DashboardRegistrationBucket, 0, 6)
	series.Week = make([]domain.DashboardRegistrationBucket, 0, 7)
	series.Month = make([]domain.DashboardRegistrationBucket, 0, 5)
	series.Year = make([]domain.DashboardRegistrationBucket, 0, 12)

	for rows.Next() {
		var period string
		var bucket domain.DashboardRegistrationBucket
		if err := rows.Scan(&period, &bucket.Key, &bucket.Label, &bucket.Title, &bucket.Count); err != nil {
			return mapDatabaseError("прочитать корзину регистраций", err)
		}
		switch period {
		case "day":
			series.Day = append(series.Day, bucket)
		case "week":
			series.Week = append(series.Week, bucket)
		case "month":
			series.Month = append(series.Month, bucket)
		case "year":
			series.Year = append(series.Year, bucket)
		default:
			return ErrInvalidInput
		}
	}
	if err := rows.Err(); err != nil {
		return mapDatabaseError("обойти временные ряды регистраций", err)
	}
	if len(series.Day) != 6 || len(series.Week) != 7 || len(series.Month) != 5 || len(series.Year) != 12 {
		return ErrInvalidState
	}
	return nil
}


func (r *StaffManagementRepository) loadDashboardLessonCompletionSeries(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
	now time.Time,
	timezone string,
	statistics *domain.DashboardStatistics,
) error {
	rows, err := tx.Query(ctx, dashboardLessonCompletionSeriesQuery, actorID, now, timezone)
	if err != nil {
		return mapDatabaseError("получить динамику завершения уроков", err)
	}
	defer rows.Close()

	statistics.LessonCompletionSeries = make([]domain.DashboardLessonCompletionBucket, 0, 14)
	for rows.Next() {
		var bucket domain.DashboardLessonCompletionBucket
		if err := rows.Scan(&bucket.Key, &bucket.Label, &bucket.Title, &bucket.Count); err != nil {
			return mapDatabaseError("прочитать динамику завершения уроков", err)
		}
		statistics.LessonCompletionSeries = append(statistics.LessonCompletionSeries, bucket)
	}
	if err := rows.Err(); err != nil {
		return mapDatabaseError("обойти динамику завершения уроков", err)
	}
	if len(statistics.LessonCompletionSeries) != 14 {
		return domain.ErrInvalidState
	}
	return nil
}

func (r *StaffManagementRepository) loadDashboardCuratorPerformance(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
	now time.Time,
	statistics *domain.DashboardStatistics,
) error {
	rows, err := tx.Query(ctx, dashboardCuratorPerformanceQuery, actorID, now)
	if err != nil {
		return mapDatabaseError("получить показатели работы кураторов", err)
	}
	defer rows.Close()

	statistics.CuratorPerformance = make([]domain.DashboardCuratorPerformanceItem, 0)
	for rows.Next() {
		var item domain.DashboardCuratorPerformanceItem
		var medianReviewHours pgtype.Float8
		if err := rows.Scan(
			&item.CuratorStaffID,
			&item.DisplayName,
			&item.ActiveStudents,
			&item.ReviewsLast30Days,
			&item.ApprovedReviewsLast30Days,
			&item.RevisionRequestsLast30Days,
			&medianReviewHours,
		); err != nil {
			return mapDatabaseError("прочитать показатели куратора", err)
		}
		if medianReviewHours.Valid {
			value := medianReviewHours.Float64
			item.MedianReviewHoursLast30Days = &value
		}
		statistics.CuratorPerformance = append(statistics.CuratorPerformance, item)
	}
	if err := rows.Err(); err != nil {
		return mapDatabaseError("обойти показатели кураторов", err)
	}
	return nil
}

func (r *StaffManagementRepository) loadDashboardLearningAnalytics(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
	statistics *domain.DashboardStatistics,
) error {
	rows, err := tx.Query(ctx, dashboardLearningAnalyticsQuery, actorID)
	if err != nil {
		return mapDatabaseError("получить аналитику обучения и прогресс курсов", err)
	}
	defer rows.Close()

	var totalStudents, assignedStudents, unassignedStudents int64
	var activeLessonParticipants, completedLessonParticipants, completedCourseParticipants int64
	var aiCourseRuns, curatorCourseRuns int64
	var progressParticipants, progressCourses, progressTotalLessons, progressCompletedLessons int64
	courseProgress := make([]domain.DashboardCourseProgressItem, 0)
	hasSummary := false

	for rows.Next() {
		hasSummary = true
		var courseID pgtype.Int8
		var courseTitle pgtype.Text
		var courseParticipants, courseTotalLessons, courseCompletedLessons pgtype.Int8
		if err := rows.Scan(
			&totalStudents,
			&assignedStudents,
			&unassignedStudents,
			&activeLessonParticipants,
			&completedLessonParticipants,
			&completedCourseParticipants,
			&aiCourseRuns,
			&curatorCourseRuns,
			&progressParticipants,
			&progressCourses,
			&progressTotalLessons,
			&progressCompletedLessons,
			&courseID,
			&courseTitle,
			&courseParticipants,
			&courseTotalLessons,
			&courseCompletedLessons,
		); err != nil {
			return mapDatabaseError("прочитать сводку прогресса курсов", err)
		}
		if courseID.Valid {
			courseProgress = append(courseProgress, domain.DashboardCourseProgressItem{
				CourseID:         courseID.Int64,
				CourseTitle:      courseTitle.String,
				Participants:     courseParticipants.Int64,
				TotalLessons:     courseTotalLessons.Int64,
				CompletedLessons: courseCompletedLessons.Int64,
				Percentage:       dashboardProgressPercentage(courseCompletedLessons.Int64, courseTotalLessons.Int64),
			})
		}
	}
	if err := rows.Err(); err != nil {
		return mapDatabaseError("обойти сводку прогресса курсов", err)
	}
	if !hasSummary {
		return domain.ErrInvalidState
	}

	statistics.Learning = domain.DashboardLearningSummary{
		ActiveParticipants:          activeLessonParticipants,
		NotLearningParticipants:     maxInt64(0, totalStudents-activeLessonParticipants),
		CompletedLessonParticipants: completedLessonParticipants,
		CompletedCourseParticipants: completedCourseParticipants,
	}
	statistics.Distributions.ParticipantStatus = dashboardDistribution(
		statistics.Participants.Total,
		dashboardDistributionValue{key: "active", label: "Активные", count: statistics.Participants.Active},
		dashboardDistributionValue{key: "inactive", label: "Неактивные", count: statistics.Participants.Inactive},
		dashboardDistributionValue{key: "blocked", label: "Заблокированные", count: statistics.Participants.Blocked},
	)
	statistics.Distributions.LearningActivity = dashboardDistribution(
		totalStudents,
		dashboardDistributionValue{key: "learning", label: "Есть активное обучение", count: activeLessonParticipants},
		dashboardDistributionValue{key: "not_learning", label: "Нет активного обучения", count: maxInt64(0, totalStudents-activeLessonParticipants)},
	)
	statistics.Distributions.CourseModes = dashboardDistribution(
		aiCourseRuns+curatorCourseRuns,
		dashboardDistributionValue{key: "ai", label: "Самостоятельно", count: aiCourseRuns},
		dashboardDistributionValue{key: "curator", label: "С куратором", count: curatorCourseRuns},
	)
	if statistics.Scope == "global" {
		statistics.Distributions.CuratorAssignments = dashboardDistribution(
			totalStudents,
			dashboardDistributionValue{key: "assigned", label: "Назначен куратор", count: assignedStudents},
			dashboardDistributionValue{key: "unassigned", label: "Не назначен", count: unassignedStudents},
		)
	}

	statistics.CourseProgress = domain.DashboardCourseProgress{
		Participants:     progressParticipants,
		Courses:          progressCourses,
		TotalLessons:     progressTotalLessons,
		CompletedLessons: progressCompletedLessons,
		Percentage:       dashboardProgressPercentage(progressCompletedLessons, progressTotalLessons),
		ByCourse:         courseProgress,
	}
	return nil
}

func maxInt64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}
