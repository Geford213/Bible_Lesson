package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// LessonProgressStore owns Learning's learner-side lesson-enrollment, answer,
// attempt and question-position persistence. Mutations never open their own
// transaction: they require the ambient StudentUnitOfWork context.
type LessonProgressStore struct {
	courseRuns *CourseRunStore
}

func NewLessonProgressStore(runtimePool *pgxpool.Pool) *LessonProgressStore {
	return &LessonProgressStore{courseRuns: NewCourseRunStore(runtimePool)}
}

var _ ports.StudentLearningStore = (*LessonProgressStore)(nil)

func (store *LessonProgressStore) StartLessonEnrollment(
	ctx context.Context,
	params domain.StartEnrollmentParams,
) (domain.Enrollment, error) {
	if params.StudentID <= 0 || params.LessonID <= 0 || params.LessonVersionID <= 0 ||
		params.CourseEnrollmentID <= 0 {
		return domain.Enrollment{}, domain.ErrInvalidIdentifier
	}
	if params.Mode != "ai" && params.Mode != "curator" {
		return domain.Enrollment{}, domain.ErrInvalidCourseRunMode
	}
	queryer, err := requireStudentExecutor(ctx, domain.StudentID(params.StudentID))
	if err != nil {
		return domain.Enrollment{}, err
	}

	// Serialize lesson-enrollment creation with pause, completion and curator
	// transfer. The exact immutable version must belong to this course-run snapshot.
	var persistedMode string
	err = queryer.QueryRow(ctx, `
		SELECT ce.mode
		FROM course_enrollments ce
		JOIN course_enrollment_lessons cel
		  ON cel.course_enrollment_id = ce.id
		 AND cel.lesson_id = $4
		 AND cel.lesson_version_id = $5
		WHERE ce.id = $1
		  AND ce.student_id = $2
		  AND ce.mode = $3
		  AND ce.status = 'in_progress'
		FOR UPDATE OF ce
	`, params.CourseEnrollmentID, params.StudentID, params.Mode,
		params.LessonID, params.LessonVersionID).Scan(&persistedMode)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Enrollment{}, domain.ErrInvalidState
	}
	if err != nil {
		return domain.Enrollment{}, mapLearningPostgresError("lock course run before lesson start", err)
	}
	if persistedMode != params.Mode {
		return domain.Enrollment{}, domain.ErrInvalidState
	}

	if _, err := queryer.Exec(ctx, `
		INSERT INTO lesson_enrollments (
			student_id, lesson_id, lesson_version_id, course_enrollment_id, mode,
			status, started_at, last_activity_at
		)
		VALUES ($1, $2, $3, $4, $5, 'in_progress', now(), now())
		ON CONFLICT DO NOTHING
	`, params.StudentID, params.LessonID, params.LessonVersionID,
		params.CourseEnrollmentID, params.Mode); err != nil {
		return domain.Enrollment{}, mapLearningPostgresError("create lesson enrollment", err)
	}

	enrollment, err := scanLearningEnrollment(queryer.QueryRow(ctx, `
		SELECT id, student_id, lesson_id, lesson_version_id, course_enrollment_id, mode,
		       current_question_id, status, started_at, completed_at,
		       last_activity_at, created_at, updated_at
		FROM lesson_enrollments
		WHERE student_id = $1
		  AND course_enrollment_id = $2
		  AND lesson_id = $3
		  AND lesson_version_id = $4
		FOR UPDATE
	`, params.StudentID, params.CourseEnrollmentID, params.LessonID, params.LessonVersionID))
	if err != nil {
		return domain.Enrollment{}, mapLearningPostgresError("load lesson enrollment after start", err)
	}
	if enrollment.Status == "cancelled" {
		return domain.Enrollment{}, domain.ErrInvalidState
	}
	return enrollment, nil
}

func (store *LessonProgressStore) GetEnrollmentForStudent(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID int64,
) (domain.Enrollment, error) {
	if !studentID.IsValid() || enrollmentID <= 0 {
		return domain.Enrollment{}, domain.ErrInvalidIdentifier
	}
	var result domain.Enrollment
	err := store.courseRuns.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		var loadErr error
		result, loadErr = scanLearningEnrollment(queryer.QueryRow(ctx, `
			SELECT id, student_id, lesson_id, lesson_version_id, course_enrollment_id, mode,
			       current_question_id, status, started_at, completed_at,
			       last_activity_at, created_at, updated_at
			FROM lesson_enrollments
			WHERE id = $1 AND student_id = $2
		`, enrollmentID, int64(studentID)))
		if errors.Is(loadErr, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return loadErr
	})
	return result, err
}

func (store *LessonProgressStore) GetCurrentForStudent(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.Enrollment, error) {
	if !studentID.IsValid() {
		return domain.Enrollment{}, domain.ErrInvalidIdentifier
	}
	var result domain.Enrollment
	err := store.courseRuns.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		var loadErr error
		result, loadErr = scanLearningEnrollment(queryer.QueryRow(ctx, `
			SELECT id, student_id, lesson_id, lesson_version_id, course_enrollment_id, mode,
			       current_question_id, status, started_at, completed_at,
			       last_activity_at, created_at, updated_at
			FROM lesson_enrollments
			WHERE student_id = $1
			  AND status = 'in_progress'
			  AND current_question_id IS NOT NULL
			  AND (course_enrollment_id IS NULL OR EXISTS (
			      SELECT 1
			      FROM course_enrollments ce
			      JOIN course_enrollment_lessons cel
			        ON cel.course_enrollment_id = ce.id
			       AND cel.lesson_id = lesson_enrollments.lesson_id
			       AND cel.lesson_version_id = lesson_enrollments.lesson_version_id
			      WHERE ce.id = lesson_enrollments.course_enrollment_id
			        AND ce.student_id = lesson_enrollments.student_id
			        AND ce.mode = lesson_enrollments.mode
			        AND ce.status = 'in_progress'
			  ))
			ORDER BY last_activity_at DESC NULLS LAST, updated_at DESC, id DESC
			LIMIT 1
		`, int64(studentID)))
		if errors.Is(loadErr, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return loadErr
	})
	return result, err
}

// GetProgress reads only Learning-owned progress/answer tables. Question totals
// and order are enriched by Application using Content & Catalog's immutable version API.
func (store *LessonProgressStore) GetProgress(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID int64,
) (domain.Progress, error) {
	if !studentID.IsValid() || enrollmentID <= 0 {
		return domain.Progress{}, domain.ErrInvalidIdentifier
	}
	var progress domain.Progress
	err := store.courseRuns.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		var loadErr error
		progress, loadErr = getLearningProgress(ctx, queryer, studentID, enrollmentID)
		return loadErr
	})
	return progress, err
}

func (store *LessonProgressStore) GetNavigationAnswerState(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, questionID, lessonVersionID int64,
) (*domain.SavedAnswer, *domain.AnswerAttempt, error) {
	if !studentID.IsValid() || enrollmentID <= 0 || questionID <= 0 || lessonVersionID <= 0 {
		return nil, nil, domain.ErrInvalidIdentifier
	}
	var saved *domain.SavedAnswer
	var latest *domain.AnswerAttempt
	err := store.courseRuns.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		var (
			answerID       pgtype.Int8
			answerText     pgtype.Text
			answerUpdated  pgtype.Timestamptz
			answerStatus   pgtype.Text
			selectedIDs    []int64
			attemptID      pgtype.Int8
			attemptAnswer  pgtype.Int8
			attemptText    pgtype.Text
			attemptStatus  pgtype.Text
			result         pgtype.Text
			explanation    pgtype.Text
			missingJSON    []byte
			provider       pgtype.Text
			model          pgtype.Text
			durationMS     pgtype.Int4
			errorCode      pgtype.Text
			attemptCreated pgtype.Timestamptz
			completedAt    pgtype.Timestamptz
			attemptOptions []int64
		)
		err := queryer.QueryRow(ctx, `
			SELECT
				sa.id, sa.answer_text, sa.updated_at, latest.processing_status,
				COALESCE((
					SELECT array_agg(sao.option_id ORDER BY sao.option_id)
					FROM student_answer_options sao
					WHERE sao.answer_id = sa.id
				), ARRAY[]::BIGINT[]),
				latest.id, latest.answer_id, latest.submitted_answer_text, latest.processing_status,
				latest.evaluation_result, latest.explanation, latest.missing_points,
				latest.provider, latest.model, latest.duration_ms, latest.error_code,
				latest.created_at, latest.completed_at,
				COALESCE((
					SELECT array_agg(ao.option_id ORDER BY ao.option_id)
					FROM answer_attempt_options ao
					WHERE ao.attempt_id = latest.id
				), ARRAY[]::BIGINT[])
			FROM lesson_enrollments le
			LEFT JOIN student_answers sa
			  ON sa.enrollment_id = le.id
			 AND sa.lesson_version_id = le.lesson_version_id
			 AND sa.question_id = $3
			LEFT JOIN LATERAL (
				SELECT aa.*
				FROM answer_attempts aa
				WHERE aa.enrollment_id = le.id
				  AND aa.lesson_version_id = le.lesson_version_id
				  AND aa.question_id = $3
				ORDER BY aa.created_at DESC, aa.id DESC
				LIMIT 1
			) latest ON TRUE
			WHERE le.student_id = $1 AND le.id = $2 AND le.lesson_version_id = $4
		`, int64(studentID), enrollmentID, questionID, lessonVersionID).Scan(
			&answerID, &answerText, &answerUpdated, &answerStatus, &selectedIDs,
			&attemptID, &attemptAnswer, &attemptText, &attemptStatus, &result,
			&explanation, &missingJSON, &provider, &model, &durationMS, &errorCode,
			&attemptCreated, &completedAt,
			&attemptOptions,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return mapLearningPostgresError("load navigation answer state", err)
		}
		if answerID.Valid {
			saved = &domain.SavedAnswer{
				AnswerID:          answerID.Int64,
				AnswerText:        answerText.String,
				SelectedOptionIDs: append([]int64(nil), selectedIDs...),
				UpdatedAt:         answerUpdated.Time,
				ProcessingStatus:  answerStatus.String,
			}
			if attemptID.Valid {
				saved.AttemptID = attemptID.Int64
			}
		}
		if attemptID.Valid {
			latest = &domain.AnswerAttempt{
				ID:                attemptID.Int64,
				AnswerID:          attemptAnswer.Int64,
				SubmittedAnswer:   attemptText.String,
				ProcessingStatus:  attemptStatus.String,
				SelectedOptionIDs: append([]int64(nil), attemptOptions...),
				CreatedAt:         attemptCreated.Time,
			}
			if result.Valid {
				value := result.String
				latest.EvaluationResult = &value
			}
			if explanation.Valid {
				value := explanation.String
				latest.Explanation = &value
			}
			if provider.Valid {
				value := provider.String
				latest.Provider = &value
			}
			if model.Valid {
				value := model.String
				latest.Model = &value
			}
			if durationMS.Valid {
				value := durationMS.Int32
				latest.DurationMS = &value
			}
			if errorCode.Valid {
				value := errorCode.String
				latest.ErrorCode = &value
			}
			if completedAt.Valid {
				value := completedAt.Time
				latest.CompletedAt = &value
			}
			if len(missingJSON) > 0 {
				if err := json.Unmarshal(missingJSON, &latest.MissingPoints); err != nil {
					return mapLearningPostgresError("decode latest attempt missing points", err)
				}
			}
		}
		return nil
	})
	return saved, latest, err
}

func (store *LessonProgressStore) ListAttemptHistory(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, questionID, lessonVersionID int64,
) ([]domain.AnswerAttempt, error) {
	if !studentID.IsValid() || enrollmentID <= 0 || questionID <= 0 || lessonVersionID <= 0 {
		return nil, domain.ErrInvalidIdentifier
	}
	var attempts []domain.AnswerAttempt
	err := store.courseRuns.withStudentExecutor(ctx, studentID, func(queryer platformpostgres.Executor) error {
		rows, err := queryer.Query(ctx, `
			SELECT
				aa.id, aa.answer_id, aa.submitted_answer_text, aa.processing_status,
				aa.evaluation_result, aa.explanation, aa.missing_points,
				aa.provider, aa.model, aa.duration_ms, aa.error_code,
				aa.created_at, aa.completed_at,
				COALESCE(options.selected_option_ids, ARRAY[]::BIGINT[])
			FROM answer_attempts aa
			JOIN lesson_enrollments le
			  ON le.id = aa.enrollment_id
			 AND le.lesson_version_id = aa.lesson_version_id
			LEFT JOIN LATERAL (
				SELECT array_agg(ao.option_id ORDER BY ao.option_id) AS selected_option_ids
				FROM answer_attempt_options ao
				WHERE ao.attempt_id = aa.id
			) options ON TRUE
			WHERE le.student_id = $1
			  AND le.id = $2
			  AND le.lesson_version_id = $4
			  AND aa.question_id = $3
			  AND (
			    le.course_enrollment_id IS NULL
			    OR EXISTS (
			      SELECT 1
			      FROM course_enrollments ce
			      JOIN course_enrollment_lessons cel
			        ON cel.course_enrollment_id = ce.id
			       AND cel.lesson_id = le.lesson_id
			       AND cel.lesson_version_id = le.lesson_version_id
			      WHERE ce.id = le.course_enrollment_id
			        AND ce.student_id = le.student_id
			        AND ce.mode = le.mode
			        AND ce.status = 'in_progress'
			    )
			  )
			ORDER BY aa.created_at DESC, aa.id DESC
		`, int64(studentID), enrollmentID, questionID, lessonVersionID)
		if err != nil {
			return mapLearningPostgresError("list learner answer attempt history", err)
		}
		defer rows.Close()

		attempts = make([]domain.AnswerAttempt, 0)
		for rows.Next() {
			var attempt domain.AnswerAttempt
			var result, explanation, provider, model, errorCode pgtype.Text
			var durationMS pgtype.Int4
			var completedAt pgtype.Timestamptz
			var missingJSON []byte
			if err := rows.Scan(
				&attempt.ID, &attempt.AnswerID, &attempt.SubmittedAnswer, &attempt.ProcessingStatus,
				&result, &explanation, &missingJSON, &provider, &model, &durationMS, &errorCode,
				&attempt.CreatedAt, &completedAt,
				&attempt.SelectedOptionIDs,
			); err != nil {
				return mapLearningPostgresError("scan learner answer attempt history", err)
			}
			if result.Valid {
				value := result.String
				attempt.EvaluationResult = &value
			}
			if explanation.Valid {
				value := explanation.String
				attempt.Explanation = &value
			}
			if provider.Valid {
				value := provider.String
				attempt.Provider = &value
			}
			if model.Valid {
				value := model.String
				attempt.Model = &value
			}
			if errorCode.Valid {
				value := errorCode.String
				attempt.ErrorCode = &value
			}
			if durationMS.Valid {
				value := durationMS.Int32
				attempt.DurationMS = &value
			}
			if completedAt.Valid {
				value := completedAt.Time
				attempt.CompletedAt = &value
			}
			if len(missingJSON) > 0 {
				if err := json.Unmarshal(missingJSON, &attempt.MissingPoints); err != nil {
					return mapLearningPostgresError("decode learner answer attempt missing points", err)
				}
			}
			if attempt.MissingPoints == nil {
				attempt.MissingPoints = []string{}
			}
			if attempt.SelectedOptionIDs == nil {
				attempt.SelectedOptionIDs = []int64{}
			}
			attempts = append(attempts, attempt)
		}
		if err := rows.Err(); err != nil {
			return mapLearningPostgresError("iterate learner answer attempt history", err)
		}
		return nil
	})
	return attempts, err
}

func (store *LessonProgressStore) SubmitAnswer(
	ctx context.Context,
	command ports.SubmitAnswerCommand,
) (domain.SavedAnswer, error) {
	params := command.Submission
	answerText := strings.TrimSpace(params.AnswerText)
	if params.StudentID <= 0 || params.EnrollmentID <= 0 || params.QuestionID <= 0 ||
		command.LessonVersionID <= 0 {
		return domain.SavedAnswer{}, domain.ErrInvalidIdentifier
	}
	if params.IdempotencyKey != "" && !isLearningUUID(params.IdempotencyKey) {
		return domain.SavedAnswer{}, domain.ErrInvalidInput
	}
	if !containsLearningID(command.QuestionIDs, params.QuestionID) {
		return domain.SavedAnswer{}, domain.ErrInvalidInput
	}
	seenOptions := make(map[int64]struct{}, len(params.SelectedOptionIDs))
	allowedOptions := make(map[int64]struct{}, len(command.AllowedOptionIDs))
	for _, optionID := range command.AllowedOptionIDs {
		if optionID <= 0 {
			return domain.SavedAnswer{}, domain.ErrInvalidIdentifier
		}
		allowedOptions[optionID] = struct{}{}
	}
	for _, optionID := range params.SelectedOptionIDs {
		if optionID <= 0 {
			return domain.SavedAnswer{}, domain.ErrInvalidIdentifier
		}
		if _, exists := seenOptions[optionID]; exists {
			return domain.SavedAnswer{}, domain.ErrInvalidInput
		}
		if _, exists := allowedOptions[optionID]; !exists {
			return domain.SavedAnswer{}, domain.ErrInvalidInput
		}
		seenOptions[optionID] = struct{}{}
	}
	queryer, err := requireStudentExecutor(ctx, domain.StudentID(params.StudentID))
	if err != nil {
		return domain.SavedAnswer{}, err
	}

	var lessonID, lessonVersionID int64
	var enrollmentStatus, enrollmentMode string
	var courseEnrollmentID pgtype.Int8
	err = queryer.QueryRow(ctx, `
		SELECT lesson_id, lesson_version_id, status, course_enrollment_id, mode
		FROM lesson_enrollments
		WHERE id = $1 AND student_id = $2
		FOR UPDATE
	`, params.EnrollmentID, params.StudentID).Scan(
		&lessonID, &lessonVersionID, &enrollmentStatus, &courseEnrollmentID, &enrollmentMode,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SavedAnswer{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.SavedAnswer{}, mapLearningPostgresError("lock lesson enrollment before answer submission", err)
	}
	if lessonVersionID != command.LessonVersionID {
		return domain.SavedAnswer{}, domain.ErrInvalidState
	}
	if enrollmentStatus == "cancelled" || (enrollmentStatus == "completed" && enrollmentMode == "curator") {
		return domain.SavedAnswer{}, domain.ErrInvalidState
	}
	if courseEnrollmentID.Valid {
		if enrollmentStatus != "in_progress" {
			return domain.SavedAnswer{}, domain.ErrInvalidState
		}
		var courseStatus string
		var lessonMatches bool
		err := queryer.QueryRow(ctx, `
			SELECT ce.status,
		       EXISTS (
		           SELECT 1
		           FROM course_enrollment_lessons cel
		           WHERE cel.course_enrollment_id = ce.id
		             AND cel.lesson_id = $3
		             AND cel.lesson_version_id = $4
		       )
		FROM course_enrollments ce
		WHERE ce.id = $1 AND ce.student_id = $2
		FOR UPDATE
		`, courseEnrollmentID.Int64, params.StudentID, lessonID, lessonVersionID).Scan(
			&courseStatus, &lessonMatches,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SavedAnswer{}, domain.ErrNotFound
		}
		if err != nil {
			return domain.SavedAnswer{}, mapLearningPostgresError("lock course run before answer submission", err)
		}
		if courseStatus != "in_progress" || !lessonMatches {
			return domain.SavedAnswer{}, domain.ErrInvalidState
		}
	}

	switch command.AnswerType {
	case "text":
		if answerText == "" || len(params.SelectedOptionIDs) != 0 {
			return domain.SavedAnswer{}, domain.ErrInvalidInput
		}
	case "single_choice":
		if answerText != "" || len(params.SelectedOptionIDs) != 1 {
			return domain.SavedAnswer{}, domain.ErrInvalidInput
		}
	case "multiple_choice":
		if answerText != "" || len(params.SelectedOptionIDs) == 0 {
			return domain.SavedAnswer{}, domain.ErrInvalidInput
		}
	default:
		return domain.SavedAnswer{}, domain.ErrInvalidState
	}

	if params.IdempotencyKey != "" {
		var replay domain.SavedAnswer
		var previousQuestionID int64
		err := queryer.QueryRow(ctx, `
			SELECT aa.id, aa.answer_id, aa.question_id, aa.submitted_answer_text,
			       aa.processing_status, sa.updated_at,
			       COALESCE((
			           SELECT array_agg(ao.option_id ORDER BY ao.option_id)
			           FROM answer_attempt_options ao
			           WHERE ao.attempt_id = aa.id
			       ), ARRAY[]::BIGINT[])
			FROM answer_attempts aa
			JOIN student_answers sa ON sa.id = aa.answer_id
			WHERE aa.enrollment_id = $1 AND aa.idempotency_key = $2::uuid
		`, params.EnrollmentID, params.IdempotencyKey).Scan(
			&replay.AttemptID, &replay.AnswerID, &previousQuestionID, &replay.AnswerText,
			&replay.ProcessingStatus, &replay.UpdatedAt, &replay.SelectedOptionIDs,
		)
		if err == nil {
			if previousQuestionID != params.QuestionID {
				return domain.SavedAnswer{}, domain.ErrConflict
			}
			replay.Replayed = true
			return replay, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.SavedAnswer{}, mapLearningPostgresError("read idempotent answer replay", err)
		}
	}

	var answerID int64
	var answerUpdatedAt pgtype.Timestamptz
	err = queryer.QueryRow(ctx, `
		INSERT INTO student_answers (enrollment_id, lesson_version_id, question_id, answer_text)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (enrollment_id, question_id)
		DO UPDATE SET answer_text = EXCLUDED.answer_text, updated_at = now()
		RETURNING id, updated_at
	`, params.EnrollmentID, lessonVersionID, params.QuestionID, answerText).Scan(&answerID, &answerUpdatedAt)
	if err != nil {
		return domain.SavedAnswer{}, mapLearningPostgresError("save current student answer", err)
	}
	if _, err := queryer.Exec(ctx, "DELETE FROM student_answer_options WHERE answer_id = $1", answerID); err != nil {
		return domain.SavedAnswer{}, mapLearningPostgresError("replace selected answer options", err)
	}
	if _, err := queryer.Exec(ctx, `
		INSERT INTO student_answer_options (answer_id, question_id, option_id)
		SELECT $1, $2, selected.option_id
		FROM unnest($3::bigint[]) AS selected(option_id)
	`, answerID, params.QuestionID, params.SelectedOptionIDs); err != nil {
		return domain.SavedAnswer{}, mapLearningPostgresError("save selected answer options", err)
	}
	if _, err := queryer.Exec(ctx, `
		UPDATE lesson_enrollments
		SET current_question_id = $2,
		    status = CASE WHEN status IN ('not_started', 'paused', 'completed') THEN 'in_progress' ELSE status END,
		    completed_at = NULL,
		    started_at = COALESCE(started_at, now()),
		    last_activity_at = now(),
		    updated_at = now()
		WHERE id = $1 AND student_id = $3
	`, params.EnrollmentID, params.QuestionID, params.StudentID); err != nil {
		return domain.SavedAnswer{}, mapLearningPostgresError("update lesson position after answer submission", err)
	}

	var idempotencyKey any
	if params.IdempotencyKey != "" {
		idempotencyKey = params.IdempotencyKey
	}
	var attemptID int64
	err = queryer.QueryRow(ctx, `
		INSERT INTO answer_attempts (
			answer_id, enrollment_id, lesson_version_id, question_id,
			idempotency_key, submitted_answer_text, processing_status
		)
		VALUES ($1, $2, $3, $4, $5::uuid, $6, 'pending')
		RETURNING id
	`, answerID, params.EnrollmentID, lessonVersionID, params.QuestionID,
		idempotencyKey, answerText).Scan(&attemptID)
	if err != nil {
		return domain.SavedAnswer{}, mapLearningPostgresError("create answer attempt", err)
	}
	if _, err := queryer.Exec(ctx, `
		INSERT INTO answer_attempt_options (attempt_id, question_id, option_id)
		SELECT $1, $2, selected.option_id
		FROM unnest($3::bigint[]) AS selected(option_id)
	`, attemptID, params.QuestionID, params.SelectedOptionIDs); err != nil {
		return domain.SavedAnswer{}, mapLearningPostgresError("save attempt answer options", err)
	}
	return domain.SavedAnswer{
		AnswerID: answerID, AttemptID: attemptID, AnswerText: answerText,
		SelectedOptionIDs: append([]int64(nil), params.SelectedOptionIDs...),
		ProcessingStatus:  "pending", UpdatedAt: answerUpdatedAt.Time,
	}, nil
}

func (store *LessonProgressStore) OpenQuestionPosition(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, lessonVersionID, questionID int64,
	questionIDs []int64,
) (domain.Progress, error) {
	if !studentID.IsValid() || enrollmentID <= 0 || lessonVersionID <= 0 || questionID <= 0 ||
		!containsLearningID(questionIDs, questionID) {
		return domain.Progress{}, domain.ErrInvalidInput
	}
	queryer, err := requireStudentExecutor(ctx, studentID)
	if err != nil {
		return domain.Progress{}, err
	}
	progress, _, err := changeLearningQuestionPosition(
		ctx, queryer, studentID, enrollmentID, lessonVersionID, 0, questionID, questionIDs, 0,
	)
	return progress, err
}

func (store *LessonProgressStore) NavigateQuestion(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, lessonVersionID, expectedQuestionID int64,
	questionIDs []int64,
	step int,
) (domain.Progress, bool, error) {
	if !studentID.IsValid() || enrollmentID <= 0 || lessonVersionID <= 0 ||
		step < -1 || step > 1 || len(questionIDs) == 0 || !validLearningSequence(questionIDs) {
		return domain.Progress{}, false, domain.ErrInvalidInput
	}
	queryer, err := requireStudentExecutor(ctx, studentID)
	if err != nil {
		return domain.Progress{}, false, err
	}
	return changeLearningQuestionPosition(
		ctx, queryer, studentID, enrollmentID, lessonVersionID,
		expectedQuestionID, 0, questionIDs, step,
	)
}

func changeLearningQuestionPosition(
	ctx context.Context,
	queryer platformpostgres.Executor,
	studentID domain.StudentID,
	enrollmentID, expectedLessonVersionID, expectedQuestionID, fixedQuestionID int64,
	questionIDs []int64,
	step int,
) (domain.Progress, bool, error) {
	var currentQuestionID pgtype.Int8
	var lessonVersionID int64
	var enrollmentStatus string
	var courseRunActive bool
	err := queryer.QueryRow(ctx, `
		SELECT e.current_question_id, e.lesson_version_id, e.status,
		       (e.course_enrollment_id IS NULL OR EXISTS (
		           SELECT 1 FROM course_enrollments ce
		           JOIN course_enrollment_lessons cel
		             ON cel.course_enrollment_id = ce.id
		            AND cel.lesson_id = e.lesson_id
		            AND cel.lesson_version_id = e.lesson_version_id
		           WHERE ce.id = e.course_enrollment_id
		             AND ce.student_id = e.student_id
		             AND ce.status = 'in_progress'
		             AND ce.mode = e.mode
		       )) AS course_run_active
		FROM lesson_enrollments e
		WHERE e.id = $2 AND e.student_id = $1
		FOR UPDATE OF e
	`, int64(studentID), enrollmentID).Scan(
		&currentQuestionID, &lessonVersionID, &enrollmentStatus, &courseRunActive,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Progress{}, false, domain.ErrNotFound
	}
	if err != nil {
		return domain.Progress{}, false, mapLearningPostgresError("lock lesson enrollment before question navigation", err)
	}
	if lessonVersionID != expectedLessonVersionID ||
		enrollmentStatus == "cancelled" || !courseRunActive {
		return domain.Progress{}, false, domain.ErrInvalidState
	}

	currentID := int64(0)
	if currentQuestionID.Valid {
		currentID = currentQuestionID.Int64
	}
	if expectedQuestionID > 0 && currentID != expectedQuestionID {
		progress, progressErr := getLearningProgress(ctx, queryer, studentID, enrollmentID)
		return progress, true, progressErr
	}

	targetQuestionID := currentID
	if fixedQuestionID > 0 {
		if !containsLearningID(questionIDs, fixedQuestionID) {
			return domain.Progress{}, false, domain.ErrNotFound
		}
		targetQuestionID = fixedQuestionID
	} else if step != 0 {
		index := indexLearningID(questionIDs, currentID)
		if currentID == 0 && step > 0 {
			index = -1
		}
		if currentID == 0 && step < 0 {
			progress, progressErr := getLearningProgress(ctx, queryer, studentID, enrollmentID)
			return progress, false, errors.Join(domain.ErrNoPreviousQuestion, progressErr)
		}
		if index < -1 || index >= len(questionIDs) {
			return domain.Progress{}, false, domain.ErrInvalidState
		}
		targetIndex := index + step
		if targetIndex < 0 {
			progress, progressErr := getLearningProgress(ctx, queryer, studentID, enrollmentID)
			return progress, false, errors.Join(domain.ErrNoPreviousQuestion, progressErr)
		}
		if targetIndex >= len(questionIDs) {
			progress, progressErr := getLearningProgress(ctx, queryer, studentID, enrollmentID)
			return progress, false, errors.Join(domain.ErrNoNextQuestion, progressErr)
		}
		targetQuestionID = questionIDs[targetIndex]
	} else if targetQuestionID == 0 {
		return domain.Progress{}, false, domain.ErrInvalidState
	}

	if !containsLearningID(questionIDs, targetQuestionID) {
		return domain.Progress{}, false, domain.ErrInvalidState
	}
	if targetQuestionID != currentID {
		var expectedCurrent any
		if currentQuestionID.Valid {
			expectedCurrent = currentQuestionID.Int64
		}
		tag, err := queryer.Exec(ctx, `
			UPDATE lesson_enrollments e
			SET current_question_id = $3, last_activity_at = now(), updated_at = now()
			WHERE e.id = $2 AND e.student_id = $1
			  AND e.status <> 'cancelled'
			  AND e.lesson_version_id = $5
			  AND e.current_question_id IS NOT DISTINCT FROM $4::BIGINT
			  AND (e.course_enrollment_id IS NULL OR EXISTS (
			      SELECT 1
			      FROM course_enrollments ce
			      JOIN course_enrollment_lessons cel
			        ON cel.course_enrollment_id = ce.id
			       AND cel.lesson_id = e.lesson_id
			       AND cel.lesson_version_id = e.lesson_version_id
			      WHERE ce.id = e.course_enrollment_id
			        AND ce.student_id = e.student_id
			        AND ce.status = 'in_progress'
			        AND ce.mode = e.mode
			  ))
		`, int64(studentID), enrollmentID, targetQuestionID, expectedCurrent, expectedLessonVersionID)
		if err != nil {
			return domain.Progress{}, false, mapLearningPostgresError("persist question position", err)
		}
		if tag.RowsAffected() != 1 {
			return domain.Progress{}, false, domain.ErrInvalidState
		}
	}
	progress, err := getLearningProgress(ctx, queryer, studentID, enrollmentID)
	return progress, false, err
}

func getLearningProgress(
	ctx context.Context,
	queryer platformpostgres.Executor,
	studentID domain.StudentID,
	enrollmentID int64,
) (domain.Progress, error) {
	var progress domain.Progress
	var courseEnrollmentID, currentID pgtype.Int8
	var startedAt, completedAt, lastActivityAt pgtype.Timestamptz
	err := queryer.QueryRow(ctx, `
		SELECT
			e.id, e.student_id, e.lesson_id, e.lesson_version_id, e.course_enrollment_id, e.mode,
			e.current_question_id, e.status, e.started_at, e.completed_at,
			e.last_activity_at, e.created_at, e.updated_at,
			count(sa.id)::INTEGER
		FROM lesson_enrollments e
		LEFT JOIN student_answers sa
		  ON sa.enrollment_id = e.id AND sa.lesson_version_id = e.lesson_version_id
		WHERE e.id = $2 AND e.student_id = $1
		GROUP BY e.id
	`, int64(studentID), enrollmentID).Scan(
		&progress.Enrollment.ID, &progress.Enrollment.StudentID,
		&progress.Enrollment.LessonID, &progress.Enrollment.LessonVersionID,
		&courseEnrollmentID, &progress.Enrollment.Mode, &currentID,
		&progress.Enrollment.Status, &startedAt, &completedAt, &lastActivityAt,
		&progress.Enrollment.CreatedAt, &progress.Enrollment.UpdatedAt,
		&progress.AnsweredQuestions,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Progress{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Progress{}, mapLearningPostgresError("read lesson progress", err)
	}
	setLearningInt64(&progress.Enrollment.CourseEnrollmentID, courseEnrollmentID)
	setLearningInt64(&progress.Enrollment.CurrentQuestionID, currentID)
	if startedAt.Valid {
		value := startedAt.Time
		progress.Enrollment.StartedAt = &value
	}
	if completedAt.Valid {
		value := completedAt.Time
		progress.Enrollment.CompletedAt = &value
	}
	if lastActivityAt.Valid {
		value := lastActivityAt.Time
		progress.Enrollment.LastActivityAt = &value
	}
	progress.RemainingQuestions = progress.TotalQuestions - progress.AnsweredQuestions
	progress.IsComplete = progress.Enrollment.Status == "completed"
	return progress, nil
}

func containsLearningID(values []int64, target int64) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func indexLearningID(values []int64, target int64) int {
	for index, value := range values {
		if value == target {
			return index
		}
	}
	return -2
}

func validLearningSequence(values []int64) bool {
	if len(values) == 0 {
		return false
	}
	seen := make(map[int64]struct{}, len(values))
	for _, value := range values {
		if value <= 0 {
			return false
		}
		if _, exists := seen[value]; exists {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

func scanLearningEnrollment(row pgx.Row) (domain.Enrollment, error) {
	var enrollment domain.Enrollment
	var courseEnrollmentID, currentQuestionID pgtype.Int8
	var startedAt, completedAt, lastActivityAt pgtype.Timestamptz
	err := row.Scan(
		&enrollment.ID, &enrollment.StudentID, &enrollment.LessonID,
		&enrollment.LessonVersionID, &courseEnrollmentID, &enrollment.Mode, &currentQuestionID,
		&enrollment.Status, &startedAt, &completedAt, &lastActivityAt,
		&enrollment.CreatedAt, &enrollment.UpdatedAt,
	)
	if err != nil {
		return domain.Enrollment{}, err
	}
	setLearningInt64(&enrollment.CourseEnrollmentID, courseEnrollmentID)
	setLearningInt64(&enrollment.CurrentQuestionID, currentQuestionID)
	if startedAt.Valid {
		value := startedAt.Time
		enrollment.StartedAt = &value
	}
	if completedAt.Valid {
		value := completedAt.Time
		enrollment.CompletedAt = &value
	}
	if lastActivityAt.Valid {
		value := lastActivityAt.Time
		enrollment.LastActivityAt = &value
	}
	return enrollment, nil
}

func setLearningInt64(target **int64, value pgtype.Int8) {
	if value.Valid {
		number := value.Int64
		*target = &number
	}
}

func isLearningUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	for index, char := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			continue
		}
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f') || (char >= 'A' && char <= 'F')) {
			return false
		}
	}
	return true
}
