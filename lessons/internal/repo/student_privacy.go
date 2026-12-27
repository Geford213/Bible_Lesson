package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StudentPrivacyRepository is constructed with the Lessons system pool and is
// called only through the authenticated internal privacy API.
type StudentPrivacyRepository struct {
	pool *pgxpool.Pool
}

func NewStudentPrivacyRepository(pool *pgxpool.Pool) *StudentPrivacyRepository {
	return &StudentPrivacyRepository{pool: pool}
}

func (r *StudentPrivacyRepository) ExportStudentLearningData(ctx context.Context, studentID int64) (json.RawMessage, error) {
	if r == nil || r.pool == nil || studentID <= 0 {
		return nil, ErrInvalidInput
	}
	var payload []byte
	err := r.pool.QueryRow(ctx, `
		SELECT jsonb_build_object(
			'format', 'bible-lesson-learning-data',
			'schema_version', 1,
			'student_id', $1,
			'exported_at', statement_timestamp(),
			'course_enrollments', COALESCE((
				SELECT jsonb_agg(to_jsonb(ce) ORDER BY ce.created_at, ce.id)
				FROM course_enrollments ce WHERE ce.student_id = $1
			), '[]'::jsonb),
			'course_enrollment_lessons', COALESCE((
				SELECT jsonb_agg(to_jsonb(cel) ORDER BY cel.course_enrollment_id, cel.position, cel.lesson_id)
				FROM course_enrollment_lessons cel
				WHERE cel.course_enrollment_id IN (
					SELECT ce.id FROM course_enrollments ce WHERE ce.student_id = $1
				)
			), '[]'::jsonb),
			'lesson_enrollments', COALESCE((
				SELECT jsonb_agg(to_jsonb(le) ORDER BY le.created_at, le.id)
				FROM lesson_enrollments le WHERE le.student_id = $1
			), '[]'::jsonb),
			'student_answers', COALESCE((
				SELECT jsonb_agg(to_jsonb(sa) ORDER BY sa.created_at, sa.id)
				FROM student_answers sa
				WHERE sa.enrollment_id IN (
					SELECT le.id FROM lesson_enrollments le WHERE le.student_id = $1
				)
			), '[]'::jsonb),
			'student_answer_options', COALESCE((
				SELECT jsonb_agg(to_jsonb(sao) ORDER BY sao.answer_id, sao.option_id)
				FROM student_answer_options sao
				WHERE sao.answer_id IN (
					SELECT sa.id FROM student_answers sa
					JOIN lesson_enrollments le ON le.id = sa.enrollment_id
					WHERE le.student_id = $1
				)
			), '[]'::jsonb),
			'answer_attempts', COALESCE((
				SELECT jsonb_agg(to_jsonb(aa) ORDER BY aa.created_at, aa.id)
				FROM answer_attempts aa
				JOIN lesson_enrollments le ON le.id = aa.enrollment_id
				WHERE le.student_id = $1
			), '[]'::jsonb),
			'answer_attempt_options', COALESCE((
				SELECT jsonb_agg(to_jsonb(ao) ORDER BY ao.attempt_id, ao.option_id)
				FROM answer_attempt_options ao
				JOIN answer_attempts aa ON aa.id = ao.attempt_id
				JOIN lesson_enrollments le ON le.id = aa.enrollment_id
				WHERE le.student_id = $1
			), '[]'::jsonb),
			'answer_attempt_reviews', COALESCE((
				SELECT jsonb_agg(to_jsonb(review) ORDER BY review.reviewed_at, review.id)
				FROM answer_attempt_reviews review
				JOIN answer_attempts aa ON aa.id = review.answer_attempt_id
				JOIN lesson_enrollments le ON le.id = aa.enrollment_id
				WHERE le.student_id = $1
			), '[]'::jsonb)
		)
	`, studentID).Scan(&payload)
	if err != nil {
		return nil, mapDatabaseError("export student learning data", err)
	}
	if !json.Valid(payload) {
		return nil, fmt.Errorf("student learning export returned invalid JSON")
	}
	return json.RawMessage(payload), nil
}

func (r *StudentPrivacyRepository) DeleteStudentLearningData(ctx context.Context, studentID int64) error {
	if r == nil || r.pool == nil || studentID <= 0 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("begin student learning data deletion", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// Delete dependent answer records before the enrollment rows that own them.
	statements := []struct {
		name string
		sql  string
	}{
		{"answer attempt options", `DELETE FROM answer_attempt_options ao USING answer_attempts aa, lesson_enrollments le WHERE ao.attempt_id = aa.id AND aa.enrollment_id = le.id AND le.student_id = $1`},
		{"answer attempt reviews", `DELETE FROM answer_attempt_reviews review USING answer_attempts aa, lesson_enrollments le WHERE review.answer_attempt_id = aa.id AND aa.enrollment_id = le.id AND le.student_id = $1`},
		{"student answer options", `DELETE FROM student_answer_options sao USING student_answers sa, lesson_enrollments le WHERE sao.answer_id = sa.id AND sa.enrollment_id = le.id AND le.student_id = $1`},
		{"answer attempts", `DELETE FROM answer_attempts aa USING lesson_enrollments le WHERE aa.enrollment_id = le.id AND le.student_id = $1`},
		{"student answers", `DELETE FROM student_answers sa USING lesson_enrollments le WHERE sa.enrollment_id = le.id AND le.student_id = $1`},
		{"lesson enrollments", `DELETE FROM lesson_enrollments WHERE student_id = $1`},
		{"course enrollment lessons", `DELETE FROM course_enrollment_lessons cel USING course_enrollments ce WHERE cel.course_enrollment_id = ce.id AND ce.student_id = $1`},
		{"course enrollments", `DELETE FROM course_enrollments WHERE student_id = $1`},
	}
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement.sql, studentID); err != nil {
			return mapDatabaseError("delete student "+statement.name, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("commit student learning data deletion", err)
	}
	return nil
}
