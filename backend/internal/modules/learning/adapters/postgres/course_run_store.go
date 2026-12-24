package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CourseRunStore persists only Learning-owned course-run and frozen-snapshot
// tables. Catalog metadata and curator assignment state are consumed through
// their module contracts, never queried here.
type CourseRunStore struct {
	runtimePool *pgxpool.Pool
}

func NewCourseRunStore(runtimePool *pgxpool.Pool) *CourseRunStore {
	return &CourseRunStore{runtimePool: runtimePool}
}

var (
	_ ports.CourseRunStore               = (*CourseRunStore)(nil)
	_ ports.UnmappedLegacyProgressReader = (*CourseRunStore)(nil)
)

func (store *CourseRunStore) FindCurrentForStudent(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.CourseRunState, error) {
	if !studentID.IsValid() {
		return domain.CourseRunState{}, domain.ErrInvalidIdentifier
	}
	var result domain.CourseRunState
	err := store.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		var runID int64
		err := queryer.QueryRow(ctx, `
			SELECT id
			FROM course_enrollments
			WHERE student_id = $1
			  AND status IN ('in_progress', 'awaiting_curator', 'paused')
			ORDER BY updated_at DESC, id DESC
			LIMIT 1
			FOR UPDATE
		`, int64(studentID)).Scan(&runID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return mapLearningPostgresError("find current course run", err)
		}
		result, err = loadCourseRunState(ctx, queryer, studentID, domain.CourseRunID(runID))
		return err
	})
	return result, err
}

func (store *CourseRunStore) FindSupersededForCourse(
	ctx context.Context,
	studentID domain.StudentID,
	courseID domain.CourseID,
) (domain.CourseRunState, error) {
	if !studentID.IsValid() || !courseID.IsValid() {
		return domain.CourseRunState{}, domain.ErrInvalidIdentifier
	}
	var result domain.CourseRunState
	err := store.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		var runID int64
		err := queryer.QueryRow(ctx, `
			SELECT id
			FROM course_enrollments
			WHERE student_id = $1
			  AND course_id = $2
			  AND status = 'superseded'
			ORDER BY run_number DESC, id DESC
			LIMIT 1
			FOR UPDATE
		`, int64(studentID), int64(courseID)).Scan(&runID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return mapLearningPostgresError("find superseded course run", err)
		}
		result, err = loadCourseRunState(ctx, queryer, studentID, domain.CourseRunID(runID))
		return err
	})
	return result, err
}

func (store *CourseRunStore) Resume(
	ctx context.Context,
	studentID domain.StudentID,
	runID domain.CourseRunID,
	curatorStaffID *int64,
) (domain.CourseRunState, error) {
	if !studentID.IsValid() || !runID.IsValid() {
		return domain.CourseRunState{}, domain.ErrInvalidIdentifier
	}
	if curatorStaffID != nil && *curatorStaffID <= 0 {
		return domain.CourseRunState{}, domain.ErrInvalidIdentifier
	}
	queryer, err := requireStudentExecutor(ctx, studentID)
	if err != nil {
		return domain.CourseRunState{}, err
	}

	tag, err := queryer.Exec(ctx, `
		UPDATE course_enrollments
		SET status = 'in_progress',
		    curator_staff_id = $3,
		    started_at = COALESCE(started_at, now()),
		    updated_at = now()
		WHERE id = $1
		  AND student_id = $2
		  AND status IN ('paused', 'superseded')
		  AND (
		      (mode = 'ai' AND $3::bigint IS NULL)
		      OR (mode = 'curator' AND $3::bigint IS NOT NULL)
		  )
	`, int64(runID), int64(studentID), curatorStaffID)
	if err != nil {
		return domain.CourseRunState{}, mapLearningPostgresError("resume course run", err)
	}
	if tag.RowsAffected() != 1 {
		return domain.CourseRunState{}, domain.ErrInvalidState
	}
	return loadCourseRunState(ctx, queryer, studentID, runID)
}

func (store *CourseRunStore) UpdateCuratorReference(
	ctx context.Context,
	studentID domain.StudentID,
	runID domain.CourseRunID,
	curatorStaffID int64,
) (domain.CourseRunState, error) {
	if !studentID.IsValid() || !runID.IsValid() || curatorStaffID <= 0 {
		return domain.CourseRunState{}, domain.ErrInvalidIdentifier
	}
	queryer, err := requireStudentExecutor(ctx, studentID)
	if err != nil {
		return domain.CourseRunState{}, err
	}

	tag, err := queryer.Exec(ctx, `
		UPDATE course_enrollments
		SET curator_staff_id = $3,
		    status = CASE
		        WHEN status = 'awaiting_curator' THEN 'in_progress'
		        ELSE status
		    END,
		    updated_at = now()
		WHERE id = $1
		  AND student_id = $2
		  AND mode = 'curator'
		  AND status IN ('in_progress', 'awaiting_curator')
	`, int64(runID), int64(studentID), curatorStaffID)
	if err != nil {
		return domain.CourseRunState{}, mapLearningPostgresError("update course run curator projection", err)
	}
	if tag.RowsAffected() != 1 {
		return domain.CourseRunState{}, domain.ErrInvalidState
	}
	return loadCourseRunState(ctx, queryer, studentID, runID)
}

func (store *CourseRunStore) HasUnmappedLegacyProgress(
	ctx context.Context,
	studentID domain.StudentID,
) (bool, error) {
	if !studentID.IsValid() {
		return false, domain.ErrInvalidIdentifier
	}

	var found bool
	err := store.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		return queryer.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM lesson_enrollments
				WHERE student_id = $1
				  AND course_enrollment_id IS NULL
				  AND status IN ('not_started', 'in_progress', 'paused')
			)
		`, int64(studentID)).Scan(&found)
	})
	if err != nil {
		return false, mapLearningPostgresError("check unmapped legacy lesson progress", err)
	}
	return found, nil
}

func (store *CourseRunStore) Create(
	ctx context.Context,
	command ports.CreateCourseRun,
) (domain.CourseRunState, error) {
	if !command.StudentID.IsValid() || !command.CourseID.IsValid() {
		return domain.CourseRunState{}, domain.ErrInvalidIdentifier
	}
	if !command.Mode.IsValid() {
		return domain.CourseRunState{}, domain.ErrInvalidCourseRunMode
	}
	if command.Mode == domain.CourseRunModeAI && command.CuratorStaffID != nil {
		return domain.CourseRunState{}, domain.ErrInvalidState
	}
	if command.Mode == domain.CourseRunModeCurator &&
		(command.CuratorStaffID == nil || *command.CuratorStaffID <= 0) {
		return domain.CourseRunState{}, domain.ErrNoCurator
	}
	if _, err := domain.NewCourseRunSnapshot(command.Lessons); err != nil {
		return domain.CourseRunState{}, err
	}

	queryer, err := requireStudentExecutor(ctx, command.StudentID)
	if err != nil {
		return domain.CourseRunState{}, err
	}

	var runNumber int32
	if err := queryer.QueryRow(ctx, `
		SELECT (COALESCE(MAX(run_number), 0) + 1)::INTEGER
		FROM course_enrollments
		WHERE student_id = $1 AND course_id = $2
	`, int64(command.StudentID), int64(command.CourseID)).Scan(&runNumber); err != nil {
		return domain.CourseRunState{}, mapLearningPostgresError("reserve course run number", err)
	}
	if runNumber <= 0 {
		return domain.CourseRunState{}, domain.ErrInvalidState
	}

	var runID int64
	if err := queryer.QueryRow(ctx, `
		INSERT INTO course_enrollments (
			student_id, course_id, run_number, mode, curator_staff_id,
			status, started_at
		)
		VALUES ($1, $2, $3, $4, $5, 'in_progress', now())
		RETURNING id
	`, int64(command.StudentID), int64(command.CourseID), runNumber,
		string(command.Mode), command.CuratorStaffID,
	).Scan(&runID); err != nil {
		return domain.CourseRunState{}, mapLearningPostgresError("create course run", err)
	}

	snapshot, err := domain.NewCourseRunSnapshot(command.Lessons)
	if err != nil {
		return domain.CourseRunState{}, err
	}
	for _, lesson := range snapshot.Lessons() {
		if _, err := queryer.Exec(ctx, `
			INSERT INTO course_enrollment_lessons (
				course_enrollment_id, lesson_id, lesson_version_id, position
			)
			VALUES ($1, $2, $3, $4)
		`, runID, int64(lesson.LessonID()), int64(lesson.LessonVersionID()), int(lesson.Position())); err != nil {
			return domain.CourseRunState{}, mapLearningPostgresError("insert course run lesson snapshot", err)
		}
	}

	return loadCourseRunState(ctx, queryer, command.StudentID, domain.CourseRunID(runID))
}

func (store *CourseRunStore) GetForStudent(
	ctx context.Context,
	studentID domain.StudentID,
	runID domain.CourseRunID,
) (domain.CourseRunState, error) {
	if !studentID.IsValid() || !runID.IsValid() {
		return domain.CourseRunState{}, domain.ErrInvalidIdentifier
	}
	var result domain.CourseRunState
	err := store.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		var loadErr error
		result, loadErr = loadCourseRunState(ctx, queryer, studentID, runID)
		return loadErr
	})
	return result, err
}

func (store *CourseRunStore) ListLessonStatuses(
	ctx context.Context,
	studentID domain.StudentID,
	runID domain.CourseRunID,
) (map[domain.LessonID]domain.CourseRunLessonStatus, error) {
	if !studentID.IsValid() || !runID.IsValid() {
		return nil, domain.ErrInvalidIdentifier
	}
	result := make(map[domain.LessonID]domain.CourseRunLessonStatus)
	err := store.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		rows, err := queryer.Query(ctx, `
			SELECT curriculum.lesson_id, lesson.status
			FROM course_enrollment_lessons curriculum
			JOIN course_enrollments run
			  ON run.id = curriculum.course_enrollment_id
			 AND run.student_id = $2
			LEFT JOIN lesson_enrollments lesson
			  ON lesson.course_enrollment_id = curriculum.course_enrollment_id
			 AND lesson.lesson_id = curriculum.lesson_id
			 AND lesson.lesson_version_id = curriculum.lesson_version_id
			WHERE curriculum.course_enrollment_id = $1
			ORDER BY curriculum.position, curriculum.lesson_id
		`, int64(runID), int64(studentID))
		if err != nil {
			return mapLearningPostgresError("list course run lesson statuses", err)
		}
		defer rows.Close()

		for rows.Next() {
			var lessonID int64
			var rawStatus pgtype.Text
			if err := rows.Scan(&lessonID, &rawStatus); err != nil {
				return mapLearningPostgresError("scan course run lesson status", err)
			}
			if !rawStatus.Valid {
				continue
			}
			status, err := domain.ParseCourseRunLessonStatus(rawStatus.String)
			if err != nil {
				return err
			}
			result[domain.LessonID(lessonID)] = status
		}
		return mapLearningPostgresError("iterate course run lesson statuses", rows.Err())
	})
	return result, err
}

func (store *CourseRunStore) withStudentExecutor(
	ctx context.Context,
	studentID domain.StudentID,
	work func(platformpostgres.Executor) error,
) error {
	if store == nil || store.runtimePool == nil {
		return ErrDatabaseUnavailable
	}
	if ctx == nil {
		return domain.ErrInvalidState
	}
	if queryer, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx); ok {
		if scopedStudentID != int64(studentID) {
			return ErrTransactionScope
		}
		return work(queryer)
	}
	if platformpostgres.HasTransaction(ctx) {
		return ErrTransactionScope
	}

	tx, err := store.runtimePool.Begin(ctx)
	if err != nil {
		return mapLearningPostgresError("begin student-scoped Learning read", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := setStudentRLS(ctx, tx, studentID); err != nil {
		return err
	}
	if err := work(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return mapLearningPostgresError("commit student-scoped Learning read", err)
	}
	return nil
}

func requireStudentExecutor(
	ctx context.Context,
	studentID domain.StudentID,
) (platformpostgres.Executor, error) {
	queryer, scopedStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx)
	if !ok {
		return nil, ErrTransactionRequired
	}
	if scopedStudentID != int64(studentID) {
		return nil, ErrTransactionScope
	}
	return queryer, nil
}

func loadCourseRunState(
	ctx context.Context,
	queryer platformpostgres.Executor,
	studentID domain.StudentID,
	runID domain.CourseRunID,
) (domain.CourseRunState, error) {
	var (
		state              domain.CourseRunState
		persistedRunID     int64
		persistedStudentID int64
		persistedCourseID  int64
		rawMode            string
		rawStatus          string
		runNumber          int32
	)
	err := queryer.QueryRow(ctx, `
		SELECT id, student_id, course_id, run_number, mode, status
		FROM course_enrollments
		WHERE id = $1 AND student_id = $2
	`, int64(runID), int64(studentID)).Scan(
		&persistedRunID, &persistedStudentID, &persistedCourseID, &runNumber, &rawMode, &rawStatus,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CourseRunState{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.CourseRunState{}, mapLearningPostgresError("load course run", err)
	}

	state.ID = domain.CourseRunID(persistedRunID)
	state.StudentID = domain.StudentID(persistedStudentID)
	state.CourseID = domain.CourseID(persistedCourseID)
	state.RunNumber, err = domain.NewRunNumber(int(runNumber))
	if err != nil {
		return domain.CourseRunState{}, err
	}
	state.Mode, err = domain.ParseCourseRunMode(rawMode)
	if err != nil {
		return domain.CourseRunState{}, err
	}
	state.Status, err = domain.ParseCourseRunStatus(rawStatus)
	if err != nil {
		return domain.CourseRunState{}, err
	}

	rows, err := queryer.Query(ctx, `
		SELECT lesson_id, lesson_version_id, position
		FROM course_enrollment_lessons
		WHERE course_enrollment_id = $1
		ORDER BY position, lesson_id
	`, int64(runID))
	if err != nil {
		return domain.CourseRunState{}, mapLearningPostgresError("load course run snapshot", err)
	}
	defer rows.Close()

	state.Lessons = make([]domain.CourseRunLesson, 0)
	for rows.Next() {
		var lessonID, versionID int64
		var position int32
		if err := rows.Scan(&lessonID, &versionID, &position); err != nil {
			return domain.CourseRunState{}, mapLearningPostgresError("scan course run snapshot", err)
		}
		typedLessonID, err := domain.NewLessonID(lessonID)
		if err != nil {
			return domain.CourseRunState{}, err
		}
		typedVersionID, err := domain.NewLessonVersionID(versionID)
		if err != nil {
			return domain.CourseRunState{}, err
		}
		typedPosition, err := domain.NewLessonPosition(int(position))
		if err != nil {
			return domain.CourseRunState{}, err
		}
		lesson, err := domain.NewCourseRunLesson(typedLessonID, typedVersionID, typedPosition)
		if err != nil {
			return domain.CourseRunState{}, err
		}
		state.Lessons = append(state.Lessons, lesson)
	}
	if err := rows.Err(); err != nil {
		return domain.CourseRunState{}, mapLearningPostgresError("iterate course run snapshot", err)
	}
	if _, err := domain.NewCourseRunSnapshot(state.Lessons); err != nil {
		return domain.CourseRunState{}, err
	}
	return state, nil
}

func setStudentRLS(ctx context.Context, tx pgx.Tx, studentID domain.StudentID) error {
	_, err := tx.Exec(ctx, `
		SELECT set_config('app.rls_student_id', $1, true),
		       set_config('app.rls_telegram_id', '', true)
	`, strconv.FormatInt(int64(studentID), 10))
	if err != nil {
		return mapLearningPostgresError("set student RLS identity", err)
	}
	return nil
}

func mapLearningPostgresError(operation string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("Learning PostgreSQL %s: %w", operation, err)
}
