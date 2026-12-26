package repository

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const courseEnrollmentSelect = `
	SELECT ce.id, ce.student_id, ce.course_id, c.title, ce.run_number,
	       ce.mode, ce.curator_staff_id, ce.status, ce.started_at,
	       ce.completed_at, ce.created_at, ce.updated_at
	FROM course_enrollments ce
	JOIN courses c ON c.id = ce.course_id
`

type CourseEnrollmentRepository struct {
	pool   *scopedPool
	runner *platformpostgres.TransactionRunner
}

func NewCourseEnrollmentRepository(pool *pgxpool.Pool) *CourseEnrollmentRepository {
	return NewCourseEnrollmentRepositoryWithPools(pool, pool)
}

// NewCourseEnrollmentRepositoryWithPools uses the runtime role for student-owned work;
// unmarked operations remain on the deny-by-default runtime pool.
func NewCourseEnrollmentRepositoryWithPools(studentPool, systemPool *pgxpool.Pool) *CourseEnrollmentRepository {
	return &CourseEnrollmentRepository{
		pool:   newScopedPoolWithPools(studentPool, systemPool),
		runner: platformpostgres.NewTransactionRunner(studentPool),
	}
}

// Start возвращает существующий запуск того же курса или создаёт новый.
// Блокировка строки students сериализует запросы одного ученика; частичный
// уникальный индекс остаётся последней защитой на уровне PostgreSQL.
func (r *CourseEnrollmentRepository) Start(
	ctx context.Context,
	studentID, courseID int64,
	mode string,
) (domain.CourseEnrollmentProgress, error) {
	if ctx == nil || studentID <= 0 || courseID <= 0 || (mode != "ai" && mode != "curator") {
		return domain.CourseEnrollmentProgress{}, ErrInvalidInput
	}
	if r == nil || r.pool == nil || r.runner == nil {
		return domain.CourseEnrollmentProgress{}, ErrInvalidState
	}
	if _, systemScoped := ctx.Value(systemRLSContextKey{}).(bool); systemScoped {
		return domain.CourseEnrollmentProgress{}, ErrInvalidState
	}
	if ambient, hasTransaction := platformpostgres.ExecutorFromContext(ctx); hasTransaction {
		scoped, scopedStudentID, isStudentTransaction := platformpostgres.StudentTransactionFromContext(ctx)
		if !isStudentTransaction || scoped != ambient || scopedStudentID != studentID {
			return domain.CourseEnrollmentProgress{}, ErrInvalidState
		}
	}
	if identity, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity); studentScoped &&
		identity.studentID > 0 && identity.studentID != studentID {
		return domain.CourseEnrollmentProgress{}, ErrInvalidState
	}
	ctx = withStudentRLS(ctx, studentID)
	var progress domain.CourseEnrollmentProgress
	err := withinPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		progress = domain.CourseEnrollmentProgress{}
		scopedCtx, err := withStudentTransactionScope(transactionCtx, executor, studentID)
		if err != nil {
			return err
		}
		value, err := r.startTx(scopedCtx, executor, studentID, courseID, mode)
		if err == nil || errors.Is(err, domain.ErrActiveCourse) || errors.Is(err, domain.ErrNoCurator) {
			progress = value
		}
		return err
	})
	if err != nil {
		if errors.Is(err, domain.ErrActiveCourse) || errors.Is(err, domain.ErrNoCurator) {
			return progress, err
		}
		return domain.CourseEnrollmentProgress{}, err
	}
	return progress, nil
}

func (r *CourseEnrollmentRepository) startTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	studentID, courseID int64,
	mode string,
) (domain.CourseEnrollmentProgress, error) {
	var err error
	var studentStatus, courseModePolicy string
	if err := tx.QueryRow(ctx, `
		SELECT account_status, course_mode_policy FROM students WHERE id = $1 FOR UPDATE
	`, studentID).Scan(&studentStatus, &courseModePolicy); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CourseEnrollmentProgress{}, ErrNotFound
		}
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("заблокировать ученика перед запуском курса", err)
	}
	if studentStatus != "active" {
		return domain.CourseEnrollmentProgress{}, ErrInvalidState
	}

	active, activeErr := scanCourseEnrollment(tx.QueryRow(ctx, courseEnrollmentSelect+`
		WHERE ce.student_id = $1
		  AND ce.status IN ('in_progress', 'awaiting_curator')
		ORDER BY ce.updated_at DESC, ce.id DESC
		LIMIT 1
		FOR UPDATE OF ce
	`, studentID))
	if activeErr == nil {
		if active.CourseID != courseID {
			progress, progressErr := r.getProgress(ctx, tx, studentID, active.ID)
			if progressErr != nil {
				return domain.CourseEnrollmentProgress{}, progressErr
			}
			return progress, domain.ErrActiveCourse
		}

		if active.Mode == "curator" {
			if err := assignCourseCoordinatorTx(ctx, tx, r.pool.systemPool, studentID); err != nil {
				if !errors.Is(err, domain.ErrNoCurator) {
					return domain.CourseEnrollmentProgress{}, err
				}
				progress, progressErr := r.getProgress(ctx, tx, studentID, active.ID)
				if progressErr != nil {
					return domain.CourseEnrollmentProgress{}, progressErr
				}
				return progress, domain.ErrNoCurator
			}
		}

		progress, progressErr := r.getProgress(ctx, tx, studentID, active.ID)
		if progressErr != nil {
			return domain.CourseEnrollmentProgress{}, progressErr
		}
		return progress, nil
	}
	if !errors.Is(activeErr, pgx.ErrNoRows) && !errors.Is(activeErr, ErrNotFound) {
		return domain.CourseEnrollmentProgress{}, activeErr
	}

	paused, pausedErr := scanCourseEnrollment(tx.QueryRow(ctx, courseEnrollmentSelect+`
		WHERE ce.student_id = $1 AND ce.status = 'paused'
		ORDER BY ce.updated_at DESC, ce.id DESC
		LIMIT 1
		FOR UPDATE OF ce
	`, studentID))
	if pausedErr == nil {
		if paused.CourseID != courseID {
			progress, progressErr := r.getProgress(ctx, tx, studentID, paused.ID)
			if progressErr != nil {
				return domain.CourseEnrollmentProgress{}, progressErr
			}
			return progress, domain.ErrActiveCourse
		}
		curatorID := int64(0)
		if paused.Mode == "curator" {
			if err := assignCourseCoordinatorTx(ctx, tx, r.pool.systemPool, studentID); err != nil {
				return domain.CourseEnrollmentProgress{}, err
			}
			curatorID, err = currentActiveCuratorTx(ctx, tx, studentID)
			if err != nil {
				return domain.CourseEnrollmentProgress{}, err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE course_enrollments
			SET status = 'in_progress',
			    curator_staff_id = NULLIF($2, 0),
			    started_at = COALESCE(started_at, now()),
			    updated_at = now()
			WHERE id = $1
		`, paused.ID, curatorID); err != nil {
			return domain.CourseEnrollmentProgress{}, mapDatabaseError("возобновить приостановленный курс", err)
		}
		progress, progressErr := r.getProgress(ctx, tx, studentID, paused.ID)
		if progressErr != nil {
			return domain.CourseEnrollmentProgress{}, progressErr
		}
		return progress, nil
	}
	if !errors.Is(pausedErr, pgx.ErrNoRows) && !errors.Is(pausedErr, ErrNotFound) {
		return domain.CourseEnrollmentProgress{}, pausedErr
	}

	// Legacy runs superseded during migration retain their answer history. Once
	// the student's current run is complete, selecting that old course resumes
	// its original run and saved mode instead of creating an empty duplicate.
	superseded, supersededErr := scanCourseEnrollment(tx.QueryRow(ctx, courseEnrollmentSelect+`
		WHERE ce.student_id = $1
		  AND ce.course_id = $2
		  AND ce.status = 'superseded'
		ORDER BY ce.run_number DESC, ce.id DESC
		LIMIT 1
		FOR UPDATE OF ce
	`, studentID, courseID))
	if supersededErr == nil {
		curatorID := int64(0)
		if superseded.Mode == "curator" {
			if err := assignCourseCoordinatorTx(ctx, tx, r.pool.systemPool, studentID); err != nil {
				return domain.CourseEnrollmentProgress{}, err
			}
			curatorID, err = currentActiveCuratorTx(ctx, tx, studentID)
			if err != nil {
				return domain.CourseEnrollmentProgress{}, err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE course_enrollments
			SET status = 'in_progress',
			    curator_staff_id = NULLIF($2, 0),
			    started_at = COALESCE(started_at, now()),
			    updated_at = now()
			WHERE id = $1
		`, superseded.ID, curatorID); err != nil {
			return domain.CourseEnrollmentProgress{}, mapDatabaseError("возобновить сохранённый старый запуск курса", err)
		}
		progress, progressErr := r.getProgress(ctx, tx, studentID, superseded.ID)
		if progressErr != nil {
			return domain.CourseEnrollmentProgress{}, progressErr
		}
		return progress, nil
	}
	if !errors.Is(supersededErr, pgx.ErrNoRows) && !errors.Is(supersededErr, ErrNotFound) {
		return domain.CourseEnrollmentProgress{}, supersededErr
	}

	// A forced-curator invitation affects only a new course run. Existing active,
	// paused, and legacy runs have already been restored above with their saved mode.
	if courseModePolicy == "curator_only" {
		mode = "curator"
	}

	var hasUnmappedLegacy bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM lesson_enrollments
			WHERE student_id = $1
			  AND course_enrollment_id IS NULL
			  AND status IN ('not_started', 'in_progress', 'paused')
		)
	`, studentID).Scan(&hasUnmappedLegacy); err != nil {
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("проверить старый незавершённый прогресс", err)
	}
	if hasUnmappedLegacy {
		return domain.CourseEnrollmentProgress{}, domain.ErrLegacyProgress
	}

	var lessonCount, readyLessonCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(cl.lesson_id)::INTEGER,
		       count(lv.id) FILTER (
		           WHERE lv.id IS NOT NULL
		             AND EXISTS (
		                 SELECT 1 FROM lesson_questions q WHERE q.lesson_version_id = lv.id
		             )
		       )::INTEGER
		FROM courses c
		LEFT JOIN course_lessons cl ON cl.course_id = c.id
		LEFT JOIN LATERAL (
			SELECT id FROM lesson_versions
			WHERE lesson_id = cl.lesson_id AND status = 'published'
			ORDER BY version_number DESC, id DESC
			LIMIT 1
		) lv ON TRUE
		WHERE c.id = $1 AND c.status = 'published'
		GROUP BY c.id
	`, courseID).Scan(&lessonCount, &readyLessonCount); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CourseEnrollmentProgress{}, ErrNotFound
		}
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("проверить опубликованный курс", err)
	}
	if lessonCount == 0 || readyLessonCount != lessonCount {
		return domain.CourseEnrollmentProgress{}, ErrInvalidState
	}

	curatorID := int64(0)
	if mode == "curator" {
		if err := assignCourseCoordinatorTx(ctx, tx, r.pool.systemPool, studentID); err != nil {
			return domain.CourseEnrollmentProgress{}, err
		}
		curatorID, err = currentActiveCuratorTx(ctx, tx, studentID)
		if err != nil {
			return domain.CourseEnrollmentProgress{}, err
		}
	}

	var runNumber int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(max(run_number), 0) + 1
		FROM course_enrollments
		WHERE student_id = $1 AND course_id = $2
	`, studentID, courseID).Scan(&runNumber); err != nil {
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("определить номер запуска курса", err)
	}

	var enrollmentID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO course_enrollments (
			student_id, course_id, run_number, mode, curator_staff_id,
			status, started_at
		)
		VALUES ($1, $2, $3, $4, NULLIF($5, 0), 'in_progress', now())
		RETURNING id
	`, studentID, courseID, runNumber, mode, curatorID).Scan(&enrollmentID); err != nil {
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("создать прохождение курса", err)
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO course_enrollment_lessons (
			course_enrollment_id, lesson_id, lesson_version_id, position
		)
		SELECT $1, cl.lesson_id, lv.id, cl.position
		FROM course_lessons cl
		JOIN LATERAL (
			SELECT id FROM lesson_versions
			WHERE lesson_id = cl.lesson_id AND status = 'published'
			ORDER BY version_number DESC, id DESC
			LIMIT 1
		) lv ON TRUE
		WHERE cl.course_id = $2
	`, enrollmentID, courseID)
	if err != nil {
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("зафиксировать обязательные уроки курса", err)
	}
	if int(tag.RowsAffected()) != lessonCount {
		return domain.CourseEnrollmentProgress{}, ErrConflict
	}

	progress, err := r.getProgress(ctx, tx, studentID, enrollmentID)
	if err != nil {
		return domain.CourseEnrollmentProgress{}, err
	}
	return progress, nil
}
