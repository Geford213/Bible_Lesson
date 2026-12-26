package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestBulkApproveLessonIsAtomicIdempotentAndSerialized(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	adminID := createStaffForCourseTest(t, ctx, pool, "administrator")
	curatorAdminID := createStaffForCourseTest(t, ctx, pool, "curator")
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id)
		SELECT $1, id FROM staff_roles WHERE role_code = 'administrator'
		ON CONFLICT DO NOTHING
	`, curatorAdminID); err != nil {
		t.Fatalf("добавить администраторскую роль закреплённому куратору: %v", err)
	}

	student := createCuratorTestStudent(t, ctx, pool, "bulk-approval-student")
	if err := NewStaffManagementRepository(pool).AssignStudentCurator(
		ctx, adminID, student.ID, curatorAdminID,
	); err != nil {
		t.Fatalf("назначить куратора ученику: %v", err)
	}

	courseID, lessonIDs, versionIDs := createCuratorQueueCourseTest(
		t, ctx, pool, fmt.Sprintf("%d", time.Now().UnixNano()), "Курс массовой проверки", []int{3},
	)
	run, err := NewCourseEnrollmentRepository(pool).Start(ctx, student.ID, courseID, "curator")
	if err != nil {
		t.Fatalf("начать курс: %v", err)
	}
	lesson := startCuratorTestLesson(t, ctx, pool, student.ID, run, lessonIDs[0], "Первый ответ")

	questionIDs := make([]int64, 0, 2)
	rows, err := pool.Query(ctx, `
		SELECT id FROM lesson_questions
		WHERE lesson_version_id = $1 AND question_number IN (2, 3)
		ORDER BY question_number
	`, versionIDs[0])
	if err != nil {
		t.Fatalf("получить дополнительные вопросы: %v", err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatalf("прочитать ID вопроса: %v", err)
		}
		questionIDs = append(questionIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("обойти дополнительные вопросы: %v", err)
	}
	rows.Close()
	if len(questionIDs) != 2 {
		t.Fatalf("получено %d дополнительных вопросов, ожидалось 2", len(questionIDs))
	}
	for i, questionID := range questionIDs {
		submitCuratorQueueAnswer(t, ctx, pool, student.ID, lesson.enrollment.ID, questionID, fmt.Sprintf("Ответ %d", i+2))
	}
	if _, err := NewEnrollmentRepository(pool).Complete(ctx, student.ID, lesson.enrollment.ID); err != nil {
		t.Fatalf("отправить урок на проверку: %v", err)
	}

	attemptIDs := make([]int64, 0, 3)
	rows, err = pool.Query(ctx, `
		SELECT attempt.id
		FROM answer_attempts attempt
		JOIN lesson_questions question ON question.id = attempt.question_id
		WHERE attempt.enrollment_id = $1
		ORDER BY question.question_number, attempt.created_at DESC, attempt.id DESC
	`, lesson.enrollment.ID)
	if err != nil {
		t.Fatalf("получить актуальные попытки урока: %v", err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatalf("прочитать ID попытки: %v", err)
		}
		attemptIDs = append(attemptIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("обойти попытки урока: %v", err)
	}
	rows.Close()
	if len(attemptIDs) != 3 {
		t.Fatalf("для урока найдено %d попыток, ожидалось 3", len(attemptIDs))
	}

	repository := NewCuratorLearningRepository(pool)
	if _, err := repository.ReviewAttempt(ctx, domain.ReviewAnswerAttemptParams{
		CuratorStaffID: curatorAdminID, AttemptID: attemptIDs[0], Decision: "approved",
	}); err != nil {
		t.Fatalf("предварительно одобрить первый ответ: %v", err)
	}

	functionName := fmt.Sprintf("bulk_approval_audit_guard_%d", time.Now().UnixNano())
	triggerName := fmt.Sprintf("bulk_approval_audit_guard_trigger_%d", time.Now().UnixNano())
	if _, err := pool.Exec(ctx, fmt.Sprintf(`
		CREATE FUNCTION public.%s() RETURNS trigger
		LANGUAGE plpgsql AS '
		BEGIN
		    IF NEW.action = ''answer_attempt.curator_review''
		       AND NEW.entity_id::text = ''%d'' THEN
		        RAISE EXCEPTION ''forced bulk approval audit failure'';
		    END IF;
		    RETURN NEW;
		END;
		'
	`, functionName, attemptIDs[2])); err != nil {
		t.Fatalf("создать функцию ошибки аудита: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, fmt.Sprintf("DROP TRIGGER IF EXISTS %s ON audit_events", triggerName))
		_, _ = pool.Exec(cleanupCtx, fmt.Sprintf("DROP FUNCTION IF EXISTS public.%s()", functionName))
	})
	if _, err := pool.Exec(ctx, fmt.Sprintf(`
		CREATE TRIGGER %s
		BEFORE INSERT ON audit_events
		FOR EACH ROW EXECUTE FUNCTION public.%s()
	`, triggerName, functionName)); err != nil {
		t.Fatalf("установить триггер ошибки аудита: %v", err)
	}

	if approved, err := repository.ApproveLesson(ctx, curatorAdminID, student.ID, run.Enrollment.ID, lessonIDs[0]); err == nil || approved != 0 {
		t.Fatalf("ошибка в середине batch должна откатить весь batch: approved=%d err=%v", approved, err)
	}
	assertBulkApprovalReviewCount(t, ctx, pool, lesson.enrollment.ID, 1)

	if _, err := pool.Exec(ctx, fmt.Sprintf("DROP TRIGGER IF EXISTS %s ON audit_events", triggerName)); err != nil {
		t.Fatalf("снять триггер ошибки аудита: %v", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf("DROP FUNCTION IF EXISTS public.%s()", functionName)); err != nil {
		t.Fatalf("удалить функцию ошибки аудита: %v", err)
	}

	// Cancel while the transaction waits for the review table. The runner must
	// roll back and release its connection without committing any review.
	lockTx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatalf("начать транзакцию блокировки: %v", err)
	}
	if _, err := lockTx.Exec(ctx, "LOCK TABLE answer_attempt_reviews IN ACCESS EXCLUSIVE MODE"); err != nil {
		_ = lockTx.Rollback(context.Background())
		t.Fatalf("заблокировать таблицу решений: %v", err)
	}
	cancelCtx, cancelBulk := context.WithTimeout(ctx, 250*time.Millisecond)
	_, cancelErr := repository.ApproveLesson(cancelCtx, curatorAdminID, student.ID, run.Enrollment.ID, lessonIDs[0])
	cancelBulk()
	if !errors.Is(cancelErr, context.DeadlineExceeded) {
		_ = lockTx.Rollback(context.Background())
		t.Fatalf("отмена bulk approval error = %v, want context.DeadlineExceeded", cancelErr)
	}
	if err := lockTx.Rollback(context.Background()); err != nil {
		t.Fatalf("снять блокировку решений: %v", err)
	}
	assertBulkApprovalReviewCount(t, ctx, pool, lesson.enrollment.ID, 1)

	// The assigned administrator/curator sends two concurrent requests. The
	// student lock serializes them: exactly one commits two reviews; the replay
	// observes both committed decisions and returns zero.
	start := make(chan struct{})
	type result struct {
		staffID  int64
		approved int
		err      error
	}
	staffIDs := []int64{curatorAdminID, curatorAdminID, adminID}
	results := make(chan result, len(staffIDs))
	var wg sync.WaitGroup
	for _, staffID := range staffIDs {
		staffID := staffID
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			approved, err := repository.ApproveLesson(ctx, staffID, student.ID, run.Enrollment.ID, lessonIDs[0])
			results <- result{staffID: staffID, approved: approved, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	totalApproved, totalReplayed, unauthorizedAdmins := 0, 0, 0
	for result := range results {
		if result.err != nil {
			if result.staffID == adminID && errors.Is(result.err, ErrNotFound) {
				unauthorizedAdmins++
				continue
			}
			t.Errorf("конкурентное подтверждение сотрудника %d завершилось ошибкой: %v", result.staffID, result.err)
			continue
		}
		switch result.approved {
		case 2:
			totalApproved++
		case 0:
			totalReplayed++
		default:
			t.Errorf("конкурентное подтверждение вернуло %d, ожидалось 0 или 2", result.approved)
		}
	}
	if totalApproved != 1 || totalReplayed != 1 || unauthorizedAdmins != 1 {
		t.Fatalf("два администратора и повторный запрос должны дать commit/replay/denial 1/1/1: committed=%d replayed=%d unauthorized=%d",
			totalApproved, totalReplayed, unauthorizedAdmins)
	}
	if approved, err := repository.ApproveLesson(ctx, curatorAdminID, student.ID, run.Enrollment.ID, lessonIDs[0]); err != nil || approved != 0 {
		t.Fatalf("повторное подтверждение должно быть идемпотентным: approved=%d err=%v", approved, err)
	}
	assertBulkApprovalReviewCount(t, ctx, pool, lesson.enrollment.ID, 3)

	var auditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM audit_events
		WHERE action = 'answer_attempt.curator_review'
		  AND entity_type = 'answer_attempt'
		  AND entity_id = ANY($1)
	`, attemptIDs).Scan(&auditCount); err != nil {
		t.Fatalf("посчитать события аудита массовой проверки: %v", err)
	}
	if auditCount != 3 {
		t.Fatalf("для трёх решений должно быть три audit events, получено %d", auditCount)
	}
}

func assertBulkApprovalReviewCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool, enrollmentID int64, want int) {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM answer_attempt_reviews review
		JOIN answer_attempts attempt ON attempt.id = review.answer_attempt_id
		WHERE attempt.enrollment_id = $1
	`, enrollmentID).Scan(&count); err != nil {
		t.Fatalf("посчитать решения по bulk approval: %v", err)
	}
	if count != want {
		t.Fatalf("количество решений после bulk approval = %d, want %d", count, want)
	}
}
