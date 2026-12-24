package repository

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestLearningAnswerAndAttemptRLSScopesByStudent(t *testing.T) {
	adminPool := integrationPool(t)
	runtimePool := roleRegressionPool(t, "RUNTIME_DATABASE_URL")
	systemPool := roleRegressionPool(t, "SYSTEM_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var studentA, studentB int64
	for index, target := range []*int64{&studentA, &studentB} {
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO students (telegram_id, display_name)
			VALUES ($1, $2) RETURNING id
		`, time.Now().UnixNano()+int64(index), fmt.Sprintf("answer-rls-student-%d-%s", index, suffix)).Scan(target); err != nil {
			t.Fatalf("создать ученика %d: %v", index, err)
		}
	}

	courseID, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, adminPool, suffix, "Курс проверки RLS ответов", 1,
	)
	var questionID int64
	if err := adminPool.QueryRow(ctx, `
		SELECT id FROM lesson_questions
		WHERE lesson_version_id = $1
		ORDER BY question_number
		LIMIT 1
	`, versionIDs[0]).Scan(&questionID); err != nil {
		t.Fatalf("получить вопрос тестового урока: %v", err)
	}

	var answerIDs, attemptIDs [2]int64
	for index, studentID := range []int64{studentA, studentB} {
		var courseRunID int64
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO course_enrollments (
				student_id, course_id, run_number, mode, status, started_at
			)
			VALUES ($1, $2, 1, 'ai', 'in_progress', now())
			RETURNING id
		`, studentID, courseID).Scan(&courseRunID); err != nil {
			t.Fatalf("создать запуск курса ученика %d: %v", index, err)
		}
		if _, err := adminPool.Exec(ctx, `
			INSERT INTO course_enrollment_lessons (
				course_enrollment_id, lesson_id, lesson_version_id, position
			)
			VALUES ($1, $2, $3, 1)
		`, courseRunID, lessonIDs[0], versionIDs[0]); err != nil {
			t.Fatalf("зафиксировать снимок курса ученика %d: %v", index, err)
		}

		var lessonRunID int64
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO lesson_enrollments (
				student_id, lesson_id, lesson_version_id, course_enrollment_id,
				mode, status, started_at, last_activity_at
			)
			VALUES ($1, $2, $3, $4, 'ai', 'in_progress', now(), now())
			RETURNING id
		`, studentID, lessonIDs[0], versionIDs[0], courseRunID).Scan(&lessonRunID); err != nil {
			t.Fatalf("создать прохождение урока ученика %d: %v", index, err)
		}
		var answerID int64
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO student_answers (
				enrollment_id, lesson_version_id, question_id, answer_text
			)
			VALUES ($1, $2, $3, $4)
			RETURNING id
		`, lessonRunID, versionIDs[0], questionID, fmt.Sprintf("Ответ ученика %d", index)).Scan(&answerID); err != nil {
			t.Fatalf("создать сохранённый ответ ученика %d: %v", index, err)
		}
		answerIDs[index] = answerID

		if err := adminPool.QueryRow(ctx, `
			INSERT INTO answer_attempts (
				answer_id, enrollment_id, lesson_version_id, question_id,
				submitted_answer_text, processing_status
			)
			VALUES ($1, $2, $3, $4, $5, 'pending')
			RETURNING id
		`, answerID, lessonRunID, versionIDs[0], questionID, fmt.Sprintf("Попытка ученика %d", index)).Scan(&attemptIDs[index]); err != nil {
			t.Fatalf("создать историю попыток ученика %d: %v", index, err)
		}
	}

	scoped := newScopedPoolWithPools(runtimePool, systemPool)
	studentCtx := withStudentRLS(ctx, studentA)

	// These queries intentionally omit student_id. PostgreSQL RLS, not an
	// application WHERE clause, must isolate the student's saved answer/history.
	var visibleAnswers, visibleAttempts int
	if err := scoped.QueryRow(studentCtx, "SELECT count(*) FROM student_answers").Scan(&visibleAnswers); err != nil {
		t.Fatalf("прочитать ответы в student scope: %v", err)
	}
	if err := scoped.QueryRow(studentCtx, "SELECT count(*) FROM answer_attempts").Scan(&visibleAttempts); err != nil {
		t.Fatalf("прочитать попытки в student scope: %v", err)
	}
	if visibleAnswers != 1 || visibleAttempts != 1 {
		t.Fatalf("RLS вернула чужие или скрыла собственные записи: answers=%d attempts=%d", visibleAnswers, visibleAttempts)
	}

	var foreignAnswers, foreignAttempts int
	if err := scoped.QueryRow(studentCtx,
		"SELECT count(*) FROM student_answers WHERE id = $1", answerIDs[1],
	).Scan(&foreignAnswers); err != nil {
		t.Fatalf("проверить прямой доступ к чужому ответу: %v", err)
	}
	if err := scoped.QueryRow(studentCtx,
		"SELECT count(*) FROM answer_attempts WHERE id = $1", attemptIDs[1],
	).Scan(&foreignAttempts); err != nil {
		t.Fatalf("проверить прямой доступ к чужой попытке: %v", err)
	}
	if foreignAnswers != 0 || foreignAttempts != 0 {
		t.Fatalf("RLS раскрыла чужие записи по известным ID: answers=%d attempts=%d",
			foreignAnswers, foreignAttempts)
	}

	// An unscoped runtime session must also fail closed.
	if err := scoped.QueryRow(ctx, "SELECT count(*) FROM student_answers").Scan(&visibleAnswers); err != nil {
		t.Fatalf("прочитать ответы без student scope: %v", err)
	}
	if err := scoped.QueryRow(ctx, "SELECT count(*) FROM answer_attempts").Scan(&visibleAttempts); err != nil {
		t.Fatalf("прочитать попытки без student scope: %v", err)
	}
	if visibleAnswers != 0 || visibleAttempts != 0 {
		t.Fatalf("runtime без scope увидел данные Learning: answers=%d attempts=%d",
			visibleAnswers, visibleAttempts)
	}
}
