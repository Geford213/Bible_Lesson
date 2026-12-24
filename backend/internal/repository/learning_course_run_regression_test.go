package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestPausedCourseRunResumesWithOriginalModeAndSnapshot(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	student, err := NewStudentRepository(pool).Create(ctx, CreateStudentParams{
		TelegramID: time.Now().UnixNano(), DisplayName: "paused-course-run-regression",
	})
	if err != nil {
		t.Fatalf("создать ученика: %v", err)
	}
	courseID, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, pool, fmt.Sprintf("%d", time.Now().UnixNano()),
		"Курс восстановления paused", 1,
	)

	courses := NewCourseEnrollmentRepository(pool)
	started, err := courses.Start(ctx, student.ID, courseID, "ai")
	if err != nil {
		t.Fatalf("начать курс: %v", err)
	}
	if started.Enrollment.RunNumber != 1 || started.Enrollment.Mode != "ai" {
		t.Fatalf("первоначальные параметры запуска неожиданны: %+v", started.Enrollment)
	}

	beforePause, err := courses.ListLessons(ctx, student.ID, started.Enrollment.ID)
	if err != nil || len(beforePause) != 1 ||
		beforePause[0].LessonID != lessonIDs[0] ||
		beforePause[0].LessonVersionID != versionIDs[0] ||
		beforePause[0].Position != 1 {
		t.Fatalf("не удалось получить первоначальный снимок: lessons=%+v err=%v", beforePause, err)
	}

	if _, err := pool.Exec(ctx, `
		UPDATE course_enrollments
		SET status = 'paused', updated_at = now()
		WHERE id = $1 AND student_id = $2
	`, started.Enrollment.ID, student.ID); err != nil {
		t.Fatalf("приостановить запуск курса: %v", err)
	}

	// A stale client mode must not replace the mode persisted by the first start.
	resumed, err := courses.Start(ctx, student.ID, courseID, "curator")
	if err != nil {
		t.Fatalf("возобновить paused-прохождение: %v", err)
	}
	if resumed.Enrollment.ID != started.Enrollment.ID ||
		resumed.Enrollment.RunNumber != started.Enrollment.RunNumber ||
		resumed.Enrollment.Mode != "ai" ||
		resumed.Enrollment.Status != "in_progress" {
		t.Fatalf("paused-прохождение не восстановилось с исходными параметрами: started=%+v resumed=%+v",
			started.Enrollment, resumed.Enrollment)
	}

	afterResume, err := courses.ListLessons(ctx, student.ID, resumed.Enrollment.ID)
	if err != nil || len(afterResume) != len(beforePause) ||
		afterResume[0].LessonID != beforePause[0].LessonID ||
		afterResume[0].LessonVersionID != beforePause[0].LessonVersionID ||
		afterResume[0].Position != beforePause[0].Position {
		t.Fatalf("восстановление изменило снимок уроков: before=%+v after=%+v err=%v",
			beforePause, afterResume, err)
	}
}

func TestCourseEnrollmentRunNumberIncrementsAfterCompletedRun(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	student, err := NewStudentRepository(pool).Create(ctx, CreateStudentParams{
		TelegramID: time.Now().UnixNano(), DisplayName: "course-run-number-regression",
	})
	if err != nil {
		t.Fatalf("создать ученика: %v", err)
	}
	courseID, _, _ := createCourseForEnrollmentTest(
		t, ctx, pool, fmt.Sprintf("%d", time.Now().UnixNano()),
		"Курс проверки номера запуска", 1,
	)

	courses := NewCourseEnrollmentRepository(pool)
	first, err := courses.Start(ctx, student.ID, courseID, "ai")
	if err != nil {
		t.Fatalf("создать первый запуск: %v", err)
	}
	if first.Enrollment.RunNumber != 1 {
		t.Fatalf("номер первого запуска = %d, ожидался 1", first.Enrollment.RunNumber)
	}

	// Seed the terminal state; this test targets run numbering, not lesson completion.
	if _, err := pool.Exec(ctx, `
		UPDATE course_enrollments
		SET status = 'completed', completed_at = now(), updated_at = now()
		WHERE id = $1 AND student_id = $2
	`, first.Enrollment.ID, student.ID); err != nil {
		t.Fatalf("завершить первый запуск для подготовки второго: %v", err)
	}

	second, err := courses.Start(ctx, student.ID, courseID, "ai")
	if err != nil {
		t.Fatalf("создать второй запуск: %v", err)
	}
	if second.Enrollment.ID == first.Enrollment.ID || second.Enrollment.RunNumber != 2 {
		t.Fatalf("второй запуск не получил новый ID и run_number=2: first=%+v second=%+v",
			first.Enrollment, second.Enrollment)
	}

	var storedRuns int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM course_enrollments
		WHERE student_id = $1 AND course_id = $2
	`, student.ID, courseID).Scan(&storedRuns); err != nil {
		t.Fatalf("посчитать сохранённые запуски: %v", err)
	}
	if storedRuns != 2 {
		t.Fatalf("сохранено запусков курса = %d, ожидалось 2", storedRuns)
	}
}

func TestCourseEnrollmentStartRollsBackWhenSnapshotInsertFails(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	student, err := NewStudentRepository(pool).Create(ctx, CreateStudentParams{
		TelegramID: time.Now().UnixNano(), DisplayName: "course-snapshot-rollback-regression",
	})
	if err != nil {
		t.Fatalf("создать ученика: %v", err)
	}
	courseID, _, _ := createCourseForEnrollmentTest(
		t, ctx, pool, fmt.Sprintf("%d", time.Now().UnixNano()),
		"Курс проверки rollback снимка", 1,
	)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	functionName := "learning_snapshot_failure_" + suffix
	triggerName := "learning_snapshot_failure_trg_" + suffix
	functionSQL := fmt.Sprintf(`
		CREATE FUNCTION public.%s() RETURNS trigger
		LANGUAGE plpgsql AS $body$
		BEGIN
			IF EXISTS (
				SELECT 1 FROM public.course_enrollments
				WHERE id = NEW.course_enrollment_id AND student_id = %d
			) THEN
				RAISE EXCEPTION 'injected course snapshot failure';
			END IF;
			RETURN NEW;
		END;
		$body$
	`, functionName, student.ID)
	if _, err := pool.Exec(ctx, functionSQL); err != nil {
		t.Fatalf("создать тестовую функцию отказа снимка: %v", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(`
		CREATE TRIGGER %s
		BEFORE INSERT ON public.course_enrollment_lessons
		FOR EACH ROW EXECUTE FUNCTION public.%s()
	`, triggerName, functionName)); err != nil {
		t.Fatalf("создать тестовый триггер отказа снимка: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DROP TRIGGER IF EXISTS "+triggerName+" ON public.course_enrollment_lessons"); err != nil {
			t.Errorf("удалить тестовый триггер отказа снимка: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DROP FUNCTION IF EXISTS public."+functionName+"()"); err != nil {
			t.Errorf("удалить тестовую функцию отказа снимка: %v", err)
		}
	})

	progress, err := NewCourseEnrollmentRepository(pool).Start(ctx, student.ID, courseID, "ai")
	if err == nil {
		t.Fatal("ожидалась ошибка вставки снимка уроков")
	}
	if progress.Enrollment.ID != 0 {
		t.Fatalf("ошибка создания снимка вернула частичный запуск: %+v", progress.Enrollment)
	}

	var runCount, snapshotCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM course_enrollments
		WHERE student_id = $1 AND course_id = $2
	`, student.ID, courseID).Scan(&runCount); err != nil {
		t.Fatalf("проверить отсутствие частичного запуска: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM course_enrollment_lessons snapshot
		JOIN course_enrollments enrollment
		  ON enrollment.id = snapshot.course_enrollment_id
		WHERE enrollment.student_id = $1 AND enrollment.course_id = $2
	`, student.ID, courseID).Scan(&snapshotCount); err != nil {
		t.Fatalf("проверить отсутствие частичного снимка: %v", err)
	}
	if runCount != 0 || snapshotCount != 0 {
		t.Fatalf("транзакция оставила частичные данные: runs=%d snapshots=%d", runCount, snapshotCount)
	}
}

var _ = domain.ErrInvalidState
