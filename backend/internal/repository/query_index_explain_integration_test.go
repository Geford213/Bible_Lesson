package repository

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func explainTextPlan(t *testing.T, ctx context.Context, pool *pgxpool.Pool, query string, args ...any) string {
	t.Helper()

	rows, err := pool.Query(ctx, query, args...)
	if err != nil {
		t.Fatalf("run EXPLAIN ANALYZE: %v", err)
	}
	defer rows.Close()

	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan EXPLAIN output: %v", err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read EXPLAIN output: %v", err)
	}
	return strings.Join(lines, "\n")
}

func requireIndexOrderedPlan(t *testing.T, plan, indexName, queryName string) {
	t.Helper()
	t.Logf("%s EXPLAIN (ANALYZE, BUFFERS):\n%s", queryName, plan)

	if !strings.Contains(plan, indexName) {
		t.Fatalf("%s plan does not use %s:\n%s", queryName, indexName, plan)
	}
	sortNode := regexp.MustCompile("(?m)^\\s*(Incremental )?Sort\\s+\\(")
	if sortNode.MatchString(plan) {
		t.Fatalf("%s plan still sorts rows instead of using the index order:\n%s", queryName, plan)
	}
}

// This test deliberately creates enough isolated test data for PostgreSQL's
// planner to compare the matching indexes against sequential scans and sorts.
// No production database is read or modified.
func TestDashboardAndAttemptHistoryUseOrderedIndexes(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	telegramBase := time.Now().UnixNano()
	courseSlugPrefix := fmt.Sprintf("explain-index-%d-", telegramBase)

	_, err := pool.Exec(ctx, `
		WITH inserted_students AS (
			INSERT INTO students (telegram_id, display_name)
			SELECT $1::BIGINT + n,
			       'explain-index-student-' || $1::TEXT || '-' || n::TEXT
			FROM generate_series(1, 1000) AS generated(n)
			RETURNING id
		),
		inserted_courses AS (
			INSERT INTO courses (slug, title, status, published_at)
			SELECT $2::TEXT || n::TEXT,
			       'EXPLAIN index course ' || n::TEXT,
			       'published',
			       now()
			FROM generate_series(1, 20) AS generated(n)
			RETURNING id
		)
		INSERT INTO course_enrollments (
			student_id, course_id, run_number, mode, status,
			started_at, completed_at, created_at, updated_at
		)
		SELECT student.id, course.id, run.run_number, 'ai',
		       CASE
		           WHEN run.run_number = 1 THEN 'cancelled'
		           WHEN run.run_number = 10 THEN 'superseded'
		           ELSE 'completed'
		       END,
		       now() - interval '30 days',
		       CASE WHEN run.run_number BETWEEN 2 AND 9 THEN now() - interval '1 day' END,
		       now() - interval '30 days' + run.run_number * interval '1 second',
		       now() - interval '1 day'
		FROM inserted_students AS student
		CROSS JOIN inserted_courses AS course
		CROSS JOIN generate_series(1, 10) AS run(run_number)
	`, telegramBase, courseSlugPrefix)
	if err != nil {
		t.Fatalf("seed course-enrollment query-plan fixture: %v", err)
	}

	var studentID int64
	if err := pool.QueryRow(ctx,
		"SELECT id FROM students WHERE telegram_id = $1",
		telegramBase+1,
	).Scan(&studentID); err != nil {
		t.Fatalf("find dashboard fixture student: %v", err)
	}
	if _, err := pool.Exec(ctx, "ANALYZE course_enrollments"); err != nil {
		t.Fatalf("analyze course_enrollments: %v", err)
	}

	dashboardQuery := `
		EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT)
		SELECT DISTINCT ON (enrollment.course_id)
		       enrollment.id,
		       enrollment.course_id,
		       course.title,
		       enrollment.mode,
		       enrollment.status,
		       enrollment.updated_at
		FROM course_enrollments AS enrollment
		JOIN courses AS course ON course.id = enrollment.course_id
		WHERE enrollment.student_id = $1
		  AND enrollment.status NOT IN ('cancelled', 'superseded')
		ORDER BY enrollment.course_id, enrollment.run_number DESC, enrollment.id DESC
	`
	dashboardPlan := explainTextPlan(t, ctx, pool, dashboardQuery, studentID)
	requireIndexOrderedPlan(
		t,
		dashboardPlan,
		"course_enrollments_student_course_latest_idx",
		"dashboard latest course run",
	)

	var lessonID, lessonVersionID, questionID int64
	if err := pool.QueryRow(ctx, "INSERT INTO lessons DEFAULT VALUES RETURNING id").Scan(&lessonID); err != nil {
		t.Fatalf("create attempt-history fixture lesson: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO lesson_versions (lesson_id, version_number, title, status)
		VALUES ($1, 1, 'EXPLAIN index test', 'draft')
		RETURNING id
	`, lessonID).Scan(&lessonVersionID); err != nil {
		t.Fatalf("create attempt-history fixture version: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer)
		VALUES ($1, 1, 'EXPLAIN index question?', 'EXPLAIN index answer')
		RETURNING id
	`, lessonVersionID).Scan(&questionID); err != nil {
		t.Fatalf("create attempt-history fixture question: %v", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO lesson_enrollments (student_id, lesson_id, lesson_version_id, mode)
		SELECT student.id, $2, $3, 'ai'
		FROM students AS student
		WHERE student.telegram_id BETWEEN $1::BIGINT + 1 AND $1::BIGINT + 1000
	`, telegramBase, lessonID, lessonVersionID); err != nil {
		t.Fatalf("create attempt-history fixture enrollments: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO student_answers (enrollment_id, lesson_version_id, question_id, answer_text)
		SELECT enrollment.id, enrollment.lesson_version_id, $2, 'EXPLAIN fixture answer'
		FROM lesson_enrollments AS enrollment
		JOIN students AS student ON student.id = enrollment.student_id
		WHERE student.telegram_id BETWEEN $1::BIGINT + 1 AND $1::BIGINT + 1000
		  AND enrollment.lesson_version_id = $3
	`, telegramBase, questionID, lessonVersionID); err != nil {
		t.Fatalf("create attempt-history fixture answers: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO answer_attempts (
			answer_id, enrollment_id, lesson_version_id, question_id,
			submitted_answer_text, processing_status, evaluation_result,
			missing_points, created_at, completed_at
		)
		SELECT answer.id, answer.enrollment_id, answer.lesson_version_id, answer.question_id,
		       'EXPLAIN fixture attempt', 'completed', 'correct', '[]'::JSONB,
		       TIMESTAMPTZ '2026-01-01 00:00:00+00',
		       TIMESTAMPTZ '2026-01-01 00:01:00+00'
		FROM student_answers AS answer
		JOIN lesson_enrollments AS enrollment ON enrollment.id = answer.enrollment_id
		JOIN students AS student ON student.id = enrollment.student_id
		CROSS JOIN generate_series(1, 50) AS attempt_number
		WHERE student.telegram_id BETWEEN $1::BIGINT + 1 AND $1::BIGINT + 1000
		  AND answer.question_id = $2
	`, telegramBase, questionID); err != nil {
		t.Fatalf("seed answer-attempt history query-plan fixture: %v", err)
	}
	if _, err := pool.Exec(ctx, "ANALYZE answer_attempts"); err != nil {
		t.Fatalf("analyze answer_attempts: %v", err)
	}

	var enrollmentID int64
	if err := pool.QueryRow(ctx, `
		SELECT enrollment.id
		FROM lesson_enrollments AS enrollment
		JOIN students AS student ON student.id = enrollment.student_id
		WHERE student.telegram_id = $1
		  AND enrollment.lesson_version_id = $2
	`, telegramBase+1, lessonVersionID).Scan(&enrollmentID); err != nil {
		t.Fatalf("find attempt-history fixture enrollment: %v", err)
	}

	attemptQuery := `
		EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT)
		SELECT attempt.id
		FROM answer_attempts AS attempt
		WHERE attempt.enrollment_id = $1
		  AND attempt.question_id = $2
		ORDER BY attempt.created_at DESC, attempt.id DESC
		LIMIT 1
	`
	attemptPlan := explainTextPlan(t, ctx, pool, attemptQuery, enrollmentID, questionID)
	requireIndexOrderedPlan(
		t,
		attemptPlan,
		"answer_attempts_history_idx",
		"latest answer attempt",
	)
}
