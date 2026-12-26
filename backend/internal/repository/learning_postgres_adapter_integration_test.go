package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	learningpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/postgres"
	learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	learningports "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func learningRuntimePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("RUNTIME_DATABASE_URL")
	if dsn == "" {
		t.Skip("RUNTIME_DATABASE_URL не задан; проверка требует отдельную БД с ролью bible_runtime")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("разобрать RUNTIME_DATABASE_URL: %v", err)
	}
	requireTestDatabaseName(t, cfg.ConnConfig.Database)
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("создать runtime pool: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("подключиться runtime ролью к тестовой БД: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func createLearningAdapterStudent(t *testing.T, ctx context.Context, pool *pgxpool.Pool, label string) int64 {
	t.Helper()
	telegramID := time.Now().UnixNano()
	student, err := NewStudentRepository(pool).Create(ctx, CreateStudentParams{
		TelegramID:  telegramID,
		DisplayName: fmt.Sprintf("%s-%d", label, telegramID),
	})
	if err != nil {
		t.Fatalf("создать тестового ученика %s: %v", label, err)
	}
	return student.ID
}

func learningSnapshotFromFixtures(t *testing.T, lessonIDs, versionIDs []int64) []learningdomain.CourseRunLesson {
	t.Helper()
	if len(lessonIDs) != len(versionIDs) {
		t.Fatal("fixture lesson/version lengths differ")
	}
	lessons := make([]learningdomain.CourseRunLesson, 0, len(lessonIDs))
	for index := range lessonIDs {
		lessonID, err := learningdomain.NewLessonID(lessonIDs[index])
		if err != nil {
			t.Fatal(err)
		}
		versionID, err := learningdomain.NewLessonVersionID(versionIDs[index])
		if err != nil {
			t.Fatal(err)
		}
		position, err := learningdomain.NewLessonPosition(index + 1)
		if err != nil {
			t.Fatal(err)
		}
		lesson, err := learningdomain.NewCourseRunLesson(lessonID, versionID, position)
		if err != nil {
			t.Fatal(err)
		}
		lessons = append(lessons, lesson)
	}
	return lessons
}

func createLearningAdapterRun(
	ctx context.Context,
	uow *learningpostgres.StudentUnitOfWork,
	store *learningpostgres.CourseRunStore,
	studentID, courseID int64,
	mode learningdomain.CourseRunMode,
	lessons []learningdomain.CourseRunLesson,
) (learningdomain.CourseRunState, error) {
	var result learningdomain.CourseRunState
	err := uow.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		var createErr error
		result, createErr = store.Create(txCtx, learningports.CreateCourseRun{
			StudentID: learningdomain.StudentID(studentID),
			CourseID:  learningdomain.CourseID(courseID),
			Mode:      mode,
			Lessons:   lessons,
		})
		return createErr
	})
	return result, err
}

func TestLearningPostgresCourseRunStoreRoundTripsSnapshotAndEnforcesStudentScope(t *testing.T) {
	testPool := integrationPool(t)
	runtimePool := learningRuntimePool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	firstStudentID := createLearningAdapterStudent(t, ctx, testPool, "learning-store-first")
	secondStudentID := createLearningAdapterStudent(t, ctx, testPool, "learning-store-second")
	courseID, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, testPool, fmt.Sprintf("%d", time.Now().UnixNano()), "Learning adapter snapshot", 2,
	)
	lessons := learningSnapshotFromFixtures(t, lessonIDs, versionIDs)
	reversed := []learningdomain.CourseRunLesson{lessons[1], lessons[0]}

	uow := learningpostgres.NewStudentUnitOfWork(runtimePool)
	store := learningpostgres.NewCourseRunStore(runtimePool)
	firstRun, err := createLearningAdapterRun(ctx, uow, store, firstStudentID, courseID, learningdomain.CourseRunModeAI, reversed)
	if err != nil {
		t.Fatalf("создать первый course run: %v", err)
	}
	secondRun, err := createLearningAdapterRun(ctx, uow, store, secondStudentID, courseID, learningdomain.CourseRunModeAI, lessons)
	if err != nil {
		t.Fatalf("создать второй course run: %v", err)
	}
	if firstRun.RunNumber != 1 || secondRun.RunNumber != 1 {
		t.Fatalf("run_number должен считаться отдельно для каждого ученика: first=%d second=%d",
			firstRun.RunNumber, secondRun.RunNumber)
	}
	if firstRun.Status != learningdomain.CourseRunStatusInProgress ||
		firstRun.Mode != learningdomain.CourseRunModeAI ||
		len(firstRun.Lessons) != 2 ||
		firstRun.Lessons[0].LessonID() != learningdomain.LessonID(lessonIDs[0]) ||
		firstRun.Lessons[1].LessonID() != learningdomain.LessonID(lessonIDs[1]) {
		t.Fatalf("сохранён неверный snapshot первого run: %+v", firstRun)
	}

	current, err := store.FindCurrentForStudent(ctx, learningdomain.StudentID(firstStudentID))
	if err != nil {
		t.Fatalf("получить текущий run: %v", err)
	}
	if current.ID != firstRun.ID || current.RunNumber != firstRun.RunNumber {
		t.Fatalf("FindCurrentForStudent вернул другой run: %+v", current)
	}
	loaded, err := store.GetForStudent(ctx, learningdomain.StudentID(firstStudentID), firstRun.ID)
	if err != nil {
		t.Fatalf("получить run по student ownership: %v", err)
	}
	if len(loaded.Lessons) != 2 ||
		loaded.Lessons[0].LessonVersionID() != learningdomain.LessonVersionID(versionIDs[0]) {
		t.Fatalf("GetForStudent потерял exact lesson version snapshot: %+v", loaded.Lessons)
	}
	statuses, err := store.ListLessonStatuses(ctx, learningdomain.StudentID(firstStudentID), firstRun.ID)
	if err != nil {
		t.Fatalf("получить lesson statuses: %v", err)
	}
	if len(statuses) != 0 {
		t.Fatalf("уроки без enrollment не должны считаться начатыми: %+v", statuses)
	}

	if _, err := store.GetForStudent(ctx, learningdomain.StudentID(firstStudentID), secondRun.ID); !errors.Is(err, learningdomain.ErrNotFound) {
		t.Fatalf("первый ученик получил run второго ученика: %v", err)
	}

	err = uow.WithinStudent(ctx, learningdomain.StudentID(firstStudentID), func(txCtx context.Context) error {
		queryer, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(txCtx)
		if !ok || scopedStudentID != firstStudentID {
			t.Fatalf("Unit of Work не передал student transaction scope: id=%d ok=%v", scopedStudentID, ok)
		}
		if _, err := store.GetForStudent(txCtx, learningdomain.StudentID(secondStudentID), secondRun.ID); !errors.Is(err, learningpostgres.ErrTransactionScope) {
			t.Fatalf("адаптер не отклонил подмену student scope: %v", err)
		}
		nestedWorkCalled := false
		if err := uow.WithinStudent(txCtx, learningdomain.StudentID(firstStudentID), func(nestedCtx context.Context) error {
			nestedWorkCalled = true
			nestedExecutor, nestedStudentID, nestedOK := platformpostgres.StudentTransactionFromContext(nestedCtx)
			if !nestedOK || nestedStudentID != firstStudentID || nestedExecutor != queryer {
				t.Fatal("вложенный Unit of Work не переиспользовал текущую Student-транзакцию")
			}
			return nil
		}); err != nil {
			t.Fatalf("вложенный Unit of Work должен присоединяться к текущей транзакции: %v", err)
		}
		if !nestedWorkCalled {
			t.Fatal("работа вложенного Unit of Work не была выполнена")
		}
		var visibleRows int
		if err := queryer.QueryRow(txCtx,
			"SELECT count(*)::INTEGER FROM course_enrollments WHERE student_id = $1",
			secondStudentID,
		).Scan(&visibleRows); err != nil {
			return err
		}
		if visibleRows != 0 {
			t.Fatalf("RLS показал строки другого ученика: %d", visibleRows)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("проверить student RLS scope: %v", err)
	}
}

func TestLearningPostgresCourseRunStoreResumesAndIncrementsRunNumber(t *testing.T) {
	testPool := integrationPool(t)
	runtimePool := learningRuntimePool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	studentID := createLearningAdapterStudent(t, ctx, testPool, "learning-store-resume")
	courseID, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, testPool, fmt.Sprintf("%d", time.Now().UnixNano()), "Learning adapter resume", 1,
	)
	lessons := learningSnapshotFromFixtures(t, lessonIDs, versionIDs)
	uow := learningpostgres.NewStudentUnitOfWork(runtimePool)
	store := learningpostgres.NewCourseRunStore(runtimePool)

	firstRun, err := createLearningAdapterRun(ctx, uow, store, studentID, courseID, learningdomain.CourseRunModeAI, lessons)
	if err != nil {
		t.Fatalf("создать первый run: %v", err)
	}
	if _, err := testPool.Exec(ctx, `
		UPDATE course_enrollments SET status = 'paused', updated_at = now()
		WHERE id = $1 AND student_id = $2
	`, int64(firstRun.ID), studentID); err != nil {
		t.Fatalf("поставить run на паузу в test fixture: %v", err)
	}

	paused, err := store.FindCurrentForStudent(ctx, learningdomain.StudentID(studentID))
	if err != nil || paused.Status != learningdomain.CourseRunStatusPaused {
		t.Fatalf("найти paused run: state=%+v err=%v", paused, err)
	}
	var resumed learningdomain.CourseRunState
	err = uow.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		var resumeErr error
		resumed, resumeErr = store.Resume(txCtx, learningdomain.StudentID(studentID), firstRun.ID, nil)
		return resumeErr
	})
	if err != nil {
		t.Fatalf("возобновить paused run: %v", err)
	}
	if resumed.ID != firstRun.ID || resumed.RunNumber != firstRun.RunNumber ||
		resumed.Mode != learningdomain.CourseRunModeAI ||
		resumed.Status != learningdomain.CourseRunStatusInProgress ||
		resumed.Lessons[0].LessonVersionID() != learningdomain.LessonVersionID(versionIDs[0]) {
		t.Fatalf("resume изменил неизменяемые поля или snapshot: %+v", resumed)
	}

	if _, err := testPool.Exec(ctx, `
		UPDATE course_enrollments
		SET status = 'completed', completed_at = now(), updated_at = now()
		WHERE id = $1 AND student_id = $2
	`, int64(firstRun.ID), studentID); err != nil {
		t.Fatalf("завершить первый run в test fixture: %v", err)
	}
	secondRun, err := createLearningAdapterRun(ctx, uow, store, studentID, courseID, learningdomain.CourseRunModeAI, lessons)
	if err != nil {
		t.Fatalf("создать второй run: %v", err)
	}
	if secondRun.RunNumber != 2 {
		t.Fatalf("run_number не увеличился после завершённого run: got=%d want=2", secondRun.RunNumber)
	}
}

func TestLearningPostgresCourseRunStoreRequiresAmbientTransactionAndRollsBackSnapshotFailure(t *testing.T) {
	testPool := integrationPool(t)
	runtimePool := learningRuntimePool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	studentID := createLearningAdapterStudent(t, ctx, testPool, "learning-store-rollback")
	courseID, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, testPool, fmt.Sprintf("%d", time.Now().UnixNano()), "Learning adapter rollback", 1,
	)
	uow := learningpostgres.NewStudentUnitOfWork(runtimePool)
	store := learningpostgres.NewCourseRunStore(runtimePool)
	lessons := learningSnapshotFromFixtures(t, lessonIDs, versionIDs)

	if _, err := store.Create(ctx, learningports.CreateCourseRun{
		StudentID: learningdomain.StudentID(studentID),
		CourseID:  learningdomain.CourseID(courseID),
		Mode:      learningdomain.CourseRunModeAI,
		Lessons:   lessons,
	}); !errors.Is(err, learningpostgres.ErrTransactionRequired) {
		t.Fatalf("Create без Unit of Work должен отклоняться, получено %v", err)
	}

	invalidVersionID, err := learningdomain.NewLessonVersionID(versionIDs[0] + 900000000)
	if err != nil {
		t.Fatal(err)
	}
	invalidLessonID, err := learningdomain.NewLessonID(lessonIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	position, err := learningdomain.NewLessonPosition(1)
	if err != nil {
		t.Fatal(err)
	}
	invalidLesson, err := learningdomain.NewCourseRunLesson(invalidLessonID, invalidVersionID, position)
	if err != nil {
		t.Fatal(err)
	}

	err = uow.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		_, createErr := store.Create(txCtx, learningports.CreateCourseRun{
			StudentID: learningdomain.StudentID(studentID),
			CourseID:  learningdomain.CourseID(courseID),
			Mode:      learningdomain.CourseRunModeAI,
			Lessons:   []learningdomain.CourseRunLesson{invalidLesson},
		})
		return createErr
	})
	if err == nil {
		t.Fatal("ожидалась ошибка FK при вставке несуществующей lesson version")
	}

	var count int
	if err := testPool.QueryRow(ctx, `
		SELECT count(*)::INTEGER FROM course_enrollments WHERE student_id = $1
	`, studentID).Scan(&count); err != nil {
		t.Fatalf("проверить rollback course_enrollments: %v", err)
	}
	if count != 0 {
		t.Fatalf("ошибка snapshot insert оставила course_enrollment row: count=%d", count)
	}
}

func TestLearningPostgresCourseRunStoreResumesSupersededAndUpdatesCoordinatorProjection(t *testing.T) {
	testPool := integrationPool(t)
	runtimePool := learningRuntimePool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	studentID := createLearningAdapterStudent(t, ctx, testPool, "learning-store-superseded")
	courseID, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, testPool, fmt.Sprintf("%d", time.Now().UnixNano()), "Learning adapter curator", 1,
	)
	lessons := learningSnapshotFromFixtures(t, lessonIDs, versionIDs)
	uow := learningpostgres.NewStudentUnitOfWork(runtimePool)
	store := learningpostgres.NewCourseRunStore(runtimePool)

	firstRun, err := createLearningAdapterRun(
		ctx, uow, store, studentID, courseID, learningdomain.CourseRunModeAI, lessons,
	)
	if err != nil {
		t.Fatalf("создать legacy run: %v", err)
	}
	if _, err := testPool.Exec(ctx, `
		UPDATE course_enrollments SET status = 'superseded', updated_at = now()
		WHERE id = $1 AND student_id = $2
	`, int64(firstRun.ID), studentID); err != nil {
		t.Fatalf("пометить legacy run superseded: %v", err)
	}

	superseded, err := store.FindSupersededForCourse(
		ctx, learningdomain.StudentID(studentID), learningdomain.CourseID(courseID),
	)
	if err != nil {
		t.Fatalf("найти superseded run: %v", err)
	}
	if superseded.ID != firstRun.ID || superseded.Status != learningdomain.CourseRunStatusSuperseded {
		t.Fatalf("найден неверный superseded run: %+v", superseded)
	}
	var resumed learningdomain.CourseRunState
	err = uow.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		var resumeErr error
		resumed, resumeErr = store.Resume(txCtx, learningdomain.StudentID(studentID), firstRun.ID, nil)
		return resumeErr
	})
	if err != nil {
		t.Fatalf("восстановить superseded run: %v", err)
	}
	if resumed.ID != firstRun.ID || resumed.RunNumber != firstRun.RunNumber ||
		resumed.Mode != learningdomain.CourseRunModeAI ||
		resumed.Status != learningdomain.CourseRunStatusInProgress ||
		resumed.Lessons[0].LessonVersionID() != learningdomain.LessonVersionID(versionIDs[0]) {
		t.Fatalf("resume изменил исходный выбор или snapshot: %+v", resumed)
	}

	if _, err := testPool.Exec(ctx, `
		UPDATE course_enrollments
		SET status = 'completed', completed_at = now(), updated_at = now()
		WHERE id = $1 AND student_id = $2
	`, int64(firstRun.ID), studentID); err != nil {
		t.Fatalf("завершить восстановленный run: %v", err)
	}

	curatorStaffID := createStaffForCourseTest(t, ctx, testPool, "curator")
	var curatorRun learningdomain.CourseRunState
	err = uow.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		var createErr error
		curatorRun, createErr = store.Create(txCtx, learningports.CreateCourseRun{
			StudentID:      learningdomain.StudentID(studentID),
			CourseID:       learningdomain.CourseID(courseID),
			Mode:           learningdomain.CourseRunModeCurator,
			CuratorStaffID: &curatorStaffID,
			Lessons:        lessons,
		})
		return createErr
	})
	if err != nil {
		t.Fatalf("создать curator run: %v", err)
	}
	if curatorRun.RunNumber != 2 || curatorRun.Mode != learningdomain.CourseRunModeCurator {
		t.Fatalf("неверная идентичность curator run: %+v", curatorRun)
	}

	if _, err := testPool.Exec(ctx, `
		UPDATE course_enrollments
		SET status = 'awaiting_curator', curator_staff_id = NULL, updated_at = now()
		WHERE id = $1 AND student_id = $2
	`, int64(curatorRun.ID), studentID); err != nil {
		t.Fatalf("подготовить run к назначению куратора: %v", err)
	}
	var updated learningdomain.CourseRunState
	err = uow.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		var updateErr error
		updated, updateErr = store.UpdateCuratorReference(
			txCtx, learningdomain.StudentID(studentID), curatorRun.ID, curatorStaffID,
		)
		return updateErr
	})
	if err != nil {
		t.Fatalf("обновить curator projection: %v", err)
	}
	if updated.ID != curatorRun.ID || updated.RunNumber != curatorRun.RunNumber ||
		updated.Mode != learningdomain.CourseRunModeCurator ||
		updated.Status != learningdomain.CourseRunStatusInProgress ||
		updated.Lessons[0].LessonVersionID() != learningdomain.LessonVersionID(versionIDs[0]) {
		t.Fatalf("обновление куратора изменило состояние или snapshot: %+v", updated)
	}

	var persistedCuratorID int64
	var persistedStatus string
	if err := testPool.QueryRow(ctx, `
		SELECT curator_staff_id, status
		FROM course_enrollments
		WHERE id = $1 AND student_id = $2
	`, int64(curatorRun.ID), studentID).Scan(&persistedCuratorID, &persistedStatus); err != nil {
		t.Fatalf("проверить сохранённую curator projection: %v", err)
	}
	if persistedCuratorID != curatorStaffID || persistedStatus != string(learningdomain.CourseRunStatusInProgress) {
		t.Fatalf("не сохранён curator projection: curator=%d status=%s", persistedCuratorID, persistedStatus)
	}
}

func TestLearningPostgresCourseRunStoreDetectsUnmappedLegacyProgress(t *testing.T) {
	testPool := integrationPool(t)
	runtimePool := learningRuntimePool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	studentID := createLearningAdapterStudent(t, ctx, testPool, "learning-store-legacy-progress")
	_, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, testPool, fmt.Sprintf("%d", time.Now().UnixNano()), "Learning legacy progress guard", 1,
	)
	store := learningpostgres.NewCourseRunStore(runtimePool)

	found, err := store.HasUnmappedLegacyProgress(ctx, learningdomain.StudentID(studentID))
	if err != nil {
		t.Fatalf("проверить отсутствие старого прогресса: %v", err)
	}
	if found {
		t.Fatal("новый ученик не должен иметь несвязанный legacy progress")
	}

	_, err = NewEnrollmentRepository(runtimePool).Start(ctx, StartEnrollmentParams{
		StudentID: studentID, LessonID: lessonIDs[0], LessonVersionID: versionIDs[0], Mode: "ai",
	})
	if err != nil {
		t.Fatalf("создать legacy lesson enrollment fixture: %v", err)
	}

	found, err = store.HasUnmappedLegacyProgress(ctx, learningdomain.StudentID(studentID))
	if err != nil {
		t.Fatalf("повторно проверить старый прогресс: %v", err)
	}
	if !found {
		t.Fatal("несвязанный незавершённый lesson enrollment должен блокировать новый course run")
	}
}
