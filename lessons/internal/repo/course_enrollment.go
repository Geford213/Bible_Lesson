package repository

import (
	"context"
	"errors"
	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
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
	pool DatabaseExecutor
	users CourseEnrollmentUserService
}

func NewCourseEnrollmentRepository(pool *pgxpool.Pool) *CourseEnrollmentRepository {
	return NewCourseEnrollmentRepositoryWithPools(pool, pool)
}

// NewCourseEnrollmentRepositoryWithPools uses the runtime role for student-owned work;
// unmarked operations remain on the deny-by-default runtime pool.
func NewCourseEnrollmentRepositoryWithPools(studentPool, systemPool *pgxpool.Pool) *CourseEnrollmentRepository {
	return &CourseEnrollmentRepository{pool: newScopedPoolWithPools(studentPool, systemPool)}
}

func NewCourseEnrollmentRepositoryWithExecutor(pool DatabaseExecutor, users CourseEnrollmentUserService) *CourseEnrollmentRepository {
	return &CourseEnrollmentRepository{pool: pool, users: users}
}

// Start возвращает существующий запуск того же курса или создаёт новый.
// Start returns an existing run or atomically snapshots current published lessons.
func (r *CourseEnrollmentRepository) Start(
	ctx context.Context,
	studentID, courseID int64,
	mode string,
) (domain.CourseEnrollmentProgress, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 || courseID <= 0 || (mode != "ai" && mode != "curator") {
		return domain.CourseEnrollmentProgress{}, ErrInvalidInput
	}
	if r.users == nil { return domain.CourseEnrollmentProgress{}, errors.New("User Service client is not configured") }
	studentContext, err := r.users.GetLearningContext(ctx, studentID)
	if err != nil { return domain.CourseEnrollmentProgress{}, err }
	if studentContext.AccountStatus != "active" { return domain.CourseEnrollmentProgress{}, ErrInvalidState }
	if studentContext.CourseModePolicy != "choice" && studentContext.CourseModePolicy != "curator_only" { return domain.CourseEnrollmentProgress{}, ErrInvalidState }
	if studentContext.CourseModePolicy == "curator_only" { mode = "curator" }
	curatorID := int64(0)
	if studentContext.ActiveCuratorStaffID != nil { curatorID = *studentContext.ActiveCuratorStaffID }
	if mode == "curator" && curatorID == 0 {
		curatorID, err = r.users.EnsureCuratorAssignment(ctx, studentID)
		if err != nil { return domain.CourseEnrollmentProgress{}, err }
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("начать запуск курса", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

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
			if err := tx.Commit(ctx); err != nil {
				return domain.CourseEnrollmentProgress{}, mapDatabaseError("зафиксировать восстановление активного курса", err)
			}
			return progress, domain.ErrActiveCourse
		}

		

		if active.Mode == "curator" && curatorID <= 0 {
			curatorID, err = r.users.EnsureCuratorAssignment(ctx, studentID)
			if err != nil { return domain.CourseEnrollmentProgress{}, err }
		}
		if active.Mode == "curator" {
			if _, err := tx.Exec(ctx, "UPDATE course_enrollments SET curator_staff_id=$2, updated_at=now() WHERE id=$1", active.ID, curatorID); err != nil {
				return domain.CourseEnrollmentProgress{}, mapDatabaseError("обновить назначение куратора курса", err)
			}
		}
		progress, progressErr := r.getProgress(ctx, tx, studentID, active.ID)
		if progressErr != nil {
			return domain.CourseEnrollmentProgress{}, progressErr
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.CourseEnrollmentProgress{}, mapDatabaseError("зафиксировать восстановление активного курса", err)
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
			if err := tx.Commit(ctx); err != nil {
				return domain.CourseEnrollmentProgress{}, mapDatabaseError("зафиксировать приостановленное прохождение", err)
			}
			return progress, domain.ErrActiveCourse
		}
		if paused.Mode == "curator" && curatorID <= 0 { return domain.CourseEnrollmentProgress{}, domain.ErrNoCurator }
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
		if err := tx.Commit(ctx); err != nil {
			return domain.CourseEnrollmentProgress{}, mapDatabaseError("зафиксировать возобновление курса", err)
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
		if superseded.Mode == "curator" && curatorID <= 0 { return domain.CourseEnrollmentProgress{}, domain.ErrNoCurator }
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
		if err := tx.Commit(ctx); err != nil {
			return domain.CourseEnrollmentProgress{}, mapDatabaseError("зафиксировать возобновление старого курса", err)
		}
		return progress, nil
	}
	if !errors.Is(supersededErr, pgx.ErrNoRows) && !errors.Is(supersededErr, ErrNotFound) {
		return domain.CourseEnrollmentProgress{}, supersededErr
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

	if mode == "curator" && curatorID <= 0 { return domain.CourseEnrollmentProgress{}, domain.ErrNoCurator }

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
	if err := tx.Commit(ctx); err != nil {
		return domain.CourseEnrollmentProgress{}, mapDatabaseError("зафиксировать запуск курса", err)
	}
	return progress, nil
}
