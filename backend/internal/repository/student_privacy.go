package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ExportPersonalData returns the records owned by one student. The student
// scope is applied to the entire read transaction and enforced by PostgreSQL RLS.
func (r *StudentRepository) ExportPersonalData(
	ctx context.Context,
	studentID int64,
) (json.RawMessage, error) {
	if studentID <= 0 {
		return nil, ErrInvalidInput
	}
	ctx = withStudentRLS(ctx, studentID)

	const query = `
		SELECT jsonb_build_object(
			'format', 'bible-lesson-personal-data',
			'schema_version', 1,
			'exported_at', statement_timestamp(),
			'profile', to_jsonb(student),

			'audit_events', COALESCE((
				SELECT jsonb_agg(to_jsonb(audit_event) ORDER BY audit_event.created_at, audit_event.id)
				FROM audit_events AS audit_event
				WHERE audit_event.entity_type = 'student'
				  AND audit_event.entity_id = student.id
			), '[]'::jsonb),

			'chat_modes', COALESCE((
				SELECT jsonb_agg(to_jsonb(chat_mode) ORDER BY chat_mode.updated_at)
				FROM student_chat_modes AS chat_mode
				WHERE chat_mode.student_id = student.id
			), '[]'::jsonb),

			'curator_assignments', COALESCE((
				SELECT jsonb_agg(to_jsonb(assignment) ORDER BY assignment.assigned_at, assignment.id)
				FROM student_curator_assignments AS assignment
				WHERE assignment.student_id = student.id
			), '[]'::jsonb),

			'course_enrollments', COALESCE((
				SELECT jsonb_agg(
					jsonb_build_object(
						'enrollment', to_jsonb(course_enrollment),
						'course_title', course.title
					)
					ORDER BY course_enrollment.created_at, course_enrollment.id
				)
				FROM course_enrollments AS course_enrollment
				JOIN courses AS course ON course.id = course_enrollment.course_id
				WHERE course_enrollment.student_id = student.id
			), '[]'::jsonb),

			'course_enrollment_lessons', COALESCE((
				SELECT jsonb_agg(
					jsonb_build_object(
						'curriculum', to_jsonb(curriculum),
						'lesson_version', jsonb_build_object(
							'title', lesson_version.title,
							'description', lesson_version.description,
							'version_number', lesson_version.version_number
						)
					)
					ORDER BY curriculum.position, curriculum.lesson_id
				)
				FROM course_enrollment_lessons AS curriculum
				JOIN course_enrollments AS course_enrollment
				  ON course_enrollment.id = curriculum.course_enrollment_id
				JOIN lesson_versions AS lesson_version
				  ON lesson_version.id = curriculum.lesson_version_id
				WHERE course_enrollment.student_id = student.id
			), '[]'::jsonb),

			'lesson_enrollments', COALESCE((
				SELECT jsonb_agg(to_jsonb(enrollment) ORDER BY enrollment.created_at, enrollment.id)
				FROM lesson_enrollments AS enrollment
				WHERE enrollment.student_id = student.id
			), '[]'::jsonb),

			'answers', COALESCE((
				SELECT jsonb_agg(
					jsonb_build_object(
						'answer', to_jsonb(answer),
						'selected_options', COALESCE((
							SELECT jsonb_agg(
								jsonb_build_object(
									'option_id', option.id,
									'option_key', option.option_key,
									'option_text', option.option_text,
									'selected_at', selected.selected_at
								)
								ORDER BY option.sort_order, option.id
							)
							FROM student_answer_options AS selected
							JOIN question_options AS option
							  ON option.id = selected.option_id
							 AND option.question_id = selected.question_id
							WHERE selected.answer_id = answer.id
							  AND selected.question_id = answer.question_id
						), '[]'::jsonb)
					)
					ORDER BY answer.created_at, answer.id
				)
				FROM student_answers AS answer
				JOIN lesson_enrollments AS enrollment
				  ON enrollment.id = answer.enrollment_id
				 AND enrollment.lesson_version_id = answer.lesson_version_id
				WHERE enrollment.student_id = student.id
			), '[]'::jsonb),

			'answer_attempts', COALESCE((
				SELECT jsonb_agg(
					jsonb_build_object(
						'attempt', to_jsonb(attempt),
						'selected_options', COALESCE((
							SELECT jsonb_agg(
								jsonb_build_object(
									'option_id', option.id,
									'option_key', option.option_key,
									'option_text', option.option_text
								)
								ORDER BY option.sort_order, option.id
							)
							FROM answer_attempt_options AS selected
							JOIN question_options AS option
							  ON option.id = selected.option_id
							 AND option.question_id = selected.question_id
							WHERE selected.attempt_id = attempt.id
							  AND selected.question_id = attempt.question_id
						), '[]'::jsonb),
						'curator_review', (
							SELECT to_jsonb(review)
							FROM answer_attempt_reviews AS review
							WHERE review.answer_attempt_id = attempt.id
						)
					)
					ORDER BY attempt.created_at, attempt.id
				)
				FROM answer_attempts AS attempt
				JOIN lesson_enrollments AS enrollment
				  ON enrollment.id = attempt.enrollment_id
				 AND enrollment.lesson_version_id = attempt.lesson_version_id
				WHERE enrollment.student_id = student.id
			), '[]'::jsonb),

			'ai_operations', COALESCE((
				SELECT jsonb_agg(to_jsonb(operation) ORDER BY operation.started_at, operation.id)
				FROM ai_operations AS operation
				JOIN answer_attempts AS attempt
				  ON attempt.id = operation.answer_attempt_id
				JOIN lesson_enrollments AS enrollment
				  ON enrollment.id = attempt.enrollment_id
				 AND enrollment.lesson_version_id = attempt.lesson_version_id
				WHERE enrollment.student_id = student.id
			), '[]'::jsonb),

			'conversations', COALESCE((
				SELECT jsonb_agg(to_jsonb(conversation) ORDER BY conversation.created_at, conversation.id)
				FROM conversations AS conversation
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),

			'conversation_participants', COALESCE((
				SELECT jsonb_agg(to_jsonb(participant) ORDER BY participant.joined_at, participant.id)
				FROM conversation_participants AS participant
				JOIN conversations AS conversation
				  ON conversation.id = participant.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),

			'conversation_messages', COALESCE((
				SELECT jsonb_agg(
					jsonb_build_object(
						'message', to_jsonb(message),
						'sender_type', CASE
							WHEN sender.student_id IS NOT NULL THEN 'student'
							ELSE 'staff'
						END
					)
					ORDER BY message.created_at, message.id
				)
				FROM conversation_messages AS message
				JOIN conversations AS conversation
				  ON conversation.id = message.conversation_id
				JOIN conversation_participants AS sender
				  ON sender.id = message.sender_participant_id
				 AND sender.conversation_id = message.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),

			'conversation_message_reads', COALESCE((
				SELECT jsonb_agg(to_jsonb(message_read) ORDER BY message_read.read_at, message_read.message_id)
				FROM conversation_message_reads AS message_read
				JOIN conversation_messages AS message
				  ON message.id = message_read.message_id
				 AND message.conversation_id = message_read.conversation_id
				JOIN conversations AS conversation
				  ON conversation.id = message.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),

			'conversation_message_deliveries', COALESCE((
				SELECT jsonb_agg(to_jsonb(delivery) ORDER BY delivery.created_at, delivery.id)
				FROM conversation_message_deliveries AS delivery
				JOIN conversation_messages AS message
				  ON message.id = delivery.message_id
				JOIN conversations AS conversation
				  ON conversation.id = message.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),

			'conversation_response_waits', COALESCE((
				SELECT jsonb_agg(to_jsonb(response_wait) ORDER BY response_wait.opened_at, response_wait.id)
				FROM conversation_response_waits AS response_wait
				JOIN conversations AS conversation
				  ON conversation.id = response_wait.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb)
		)
		FROM students AS student
		WHERE student.id = $1
	`

	var payload []byte
	if err := r.pool.QueryRow(ctx, query, studentID).Scan(&payload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, mapDatabaseError("экспортировать персональные данные ученика", err)
	}
	if !json.Valid(payload) {
		return nil, fmt.Errorf("экспорт персональных данных ученика вернул некорректный JSON")
	}
	return json.RawMessage(payload), nil
}

// DeletePersonalData removes the student's application records atomically.
// Shared course content and AI usage counters remain; AI operation rows lose
// their answer_attempt_id through the FK's ON DELETE SET NULL action.
func (r *StudentRepository) DeletePersonalData(ctx context.Context, studentID int64) error {
	if studentID <= 0 {
		return ErrInvalidInput
	}
	ctx = withStudentRLS(ctx, studentID)

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapDatabaseError("начать удаление персональных данных ученика", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	var lockedID int64
	if err := tx.QueryRow(ctx, `
		SELECT id
		FROM students
		WHERE id = $1
		FOR UPDATE
	`, studentID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("заблокировать запись ученика перед удалением", err)
	}

	// Remove dependent rows from the leaves toward their parents. These
	// statements run in the same RLS-scoped transaction as the final student
	// delete; the database therefore cannot remove another student's records.
	statements := []struct {
		name string
		sql  string
	}{
		{
			name: "response reminder waits",
			sql: `DELETE FROM conversation_response_waits AS wait
				USING conversations AS conversation
				WHERE wait.conversation_id = conversation.id
				  AND conversation.student_id = $1`,
		},
		{
			name: "Telegram message delivery records",
			sql: `DELETE FROM conversation_message_deliveries AS delivery
				USING conversation_messages AS message
				JOIN conversations AS conversation
				  ON conversation.id = message.conversation_id
				WHERE delivery.message_id = message.id
				  AND conversation.student_id = $1`,
		},
		{
			name: "conversation message read records",
			sql: `DELETE FROM conversation_message_reads AS message_read
				USING conversation_messages AS message
				JOIN conversations AS conversation
				  ON conversation.id = message.conversation_id
				WHERE message_read.message_id = message.id
				  AND message_read.conversation_id = message.conversation_id
				  AND conversation.student_id = $1`,
		},
		{
			name: "conversation messages",
			sql: `DELETE FROM conversation_messages AS message
				USING conversations AS conversation
				WHERE message.conversation_id = conversation.id
				  AND conversation.student_id = $1`,
		},
		{
			name: "conversation participants",
			sql: `DELETE FROM conversation_participants AS participant
				USING conversations AS conversation
				WHERE participant.conversation_id = conversation.id
				  AND conversation.student_id = $1`,
		},
		{
			name: "conversations",
			sql: `DELETE FROM conversations
				WHERE student_id = $1`,
		},
		{
			name: "curator answer reviews",
			sql: `DELETE FROM answer_attempt_reviews AS review
				USING answer_attempts AS attempt
				JOIN lesson_enrollments AS enrollment
				  ON enrollment.id = attempt.enrollment_id
				 AND enrollment.lesson_version_id = attempt.lesson_version_id
				WHERE review.answer_attempt_id = attempt.id
				  AND enrollment.student_id = $1`,
		},
		{
			name: "selected answer attempt options",
			sql: `DELETE FROM answer_attempt_options AS selected
				USING answer_attempts AS attempt
				JOIN lesson_enrollments AS enrollment
				  ON enrollment.id = attempt.enrollment_id
				 AND enrollment.lesson_version_id = attempt.lesson_version_id
				WHERE selected.attempt_id = attempt.id
				  AND enrollment.student_id = $1`,
		},
		{
			name: "selected answer options",
			sql: `DELETE FROM student_answer_options AS selected
				USING student_answers AS answer
				JOIN lesson_enrollments AS enrollment
				  ON enrollment.id = answer.enrollment_id
				 AND enrollment.lesson_version_id = answer.lesson_version_id
				WHERE selected.answer_id = answer.id
				  AND enrollment.student_id = $1`,
		},
		{
			name: "answer attempts",
			sql: `DELETE FROM answer_attempts AS attempt
				USING lesson_enrollments AS enrollment
				WHERE attempt.enrollment_id = enrollment.id
				  AND attempt.lesson_version_id = enrollment.lesson_version_id
				  AND enrollment.student_id = $1`,
		},
		{
			name: "student answers",
			sql: `DELETE FROM student_answers AS answer
				USING lesson_enrollments AS enrollment
				WHERE answer.enrollment_id = enrollment.id
				  AND answer.lesson_version_id = enrollment.lesson_version_id
				  AND enrollment.student_id = $1`,
		},
		{
			name: "course curriculum snapshots",
			sql: `DELETE FROM course_enrollment_lessons AS curriculum
				USING course_enrollments AS course_enrollment
				WHERE curriculum.course_enrollment_id = course_enrollment.id
				  AND course_enrollment.student_id = $1`,
		},
		{
			name: "lesson enrollments",
			sql: `DELETE FROM lesson_enrollments
				WHERE student_id = $1`,
		},
		{
			name: "course enrollments",
			sql: `DELETE FROM course_enrollments
				WHERE student_id = $1`,
		},
		{
			name: "curator assignments",
			sql: `DELETE FROM student_curator_assignments
				WHERE student_id = $1`,
		},
		{
			name: "student chat preferences",
			sql: `DELETE FROM student_chat_modes
				WHERE student_id = $1`,
		},
	}

	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement.sql, studentID); err != nil {
			return mapDatabaseError("удалить "+statement.name+" ученика", err)
		}
	}

	tag, err := tx.Exec(ctx, "DELETE FROM students WHERE id = $1", studentID)
	if err != nil {
		return mapDatabaseError("удалить профиль ученика", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать удаление персональных данных ученика", err)
	}
	return nil
}
