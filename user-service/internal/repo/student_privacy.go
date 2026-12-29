package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ExportPersonalData reads only User Service-owned records. Learning records are
// gathered by the Lessons HTTP privacy contract in the application layer.
func (r *StudentRepository) ExportPersonalData(ctx context.Context, studentID int64) (json.RawMessage, error) {
	if r == nil || r.pool == nil || studentID <= 0 {
		return nil, ErrInvalidInput
	}
	ctx = withStudentRLS(ctx, studentID)

	const query = `
		SELECT jsonb_build_object(
			'format', 'bible-lesson-user-data',
			'schema_version', 1,
			'exported_at', statement_timestamp(),
			'profile', to_jsonb(student),
			'curator_assignments', COALESCE((
				SELECT jsonb_agg(to_jsonb(assignment) ORDER BY assignment.assigned_at, assignment.id)
				FROM "user".student_curator_assignments assignment
				WHERE assignment.student_id = student.id
			), '[]'::jsonb),
			'conversations', COALESCE((
				SELECT jsonb_agg(to_jsonb(conversation) ORDER BY conversation.created_at, conversation.id)
				FROM "user".conversations conversation
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),
			'conversation_participants', COALESCE((
				SELECT jsonb_agg(to_jsonb(participant) ORDER BY participant.joined_at, participant.id)
				FROM "user".conversation_participants participant
				JOIN "user".conversations conversation
				  ON conversation.id = participant.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),
			'conversation_messages', COALESCE((
				SELECT jsonb_agg(to_jsonb(message) ORDER BY message.created_at, message.id)
				FROM "user".conversation_messages message
				JOIN "user".conversations conversation
				  ON conversation.id = message.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),
			'conversation_message_reads', COALESCE((
				SELECT jsonb_agg(to_jsonb(message_read) ORDER BY message_read.read_at, message_read.message_id)
				FROM "user".conversation_message_reads message_read
				JOIN "user".conversations conversation
				  ON conversation.id = message_read.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),
			'conversation_message_deliveries', COALESCE((
				SELECT jsonb_agg(to_jsonb(delivery) ORDER BY delivery.created_at, delivery.id)
				FROM "user".conversation_message_deliveries delivery
				JOIN "user".conversation_messages message
				  ON message.id = delivery.message_id
				JOIN "user".conversations conversation
				  ON conversation.id = message.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),
			'conversation_response_waits', COALESCE((
				SELECT jsonb_agg(to_jsonb(response_wait) ORDER BY response_wait.opened_at, response_wait.id)
				FROM "user".conversation_response_waits response_wait
				JOIN "user".conversations conversation
				  ON conversation.id = response_wait.conversation_id
				WHERE conversation.student_id = student.id
			), '[]'::jsonb),
			'chat_modes', COALESCE((
				SELECT jsonb_agg(to_jsonb(chat_mode) ORDER BY chat_mode.updated_at)
				FROM "user".student_chat_modes chat_mode
				WHERE chat_mode.student_id = student.id
			), '[]'::jsonb),
			'staff_event_notifications', COALESCE((
				SELECT jsonb_agg(to_jsonb(notification) ORDER BY notification.created_at, notification.id)
				FROM "user".staff_event_notification_deliveries notification
				WHERE notification.student_id = student.id
			), '[]'::jsonb)
		)
		FROM "user".students student
		WHERE student.id = $1
	`

	var payload []byte
	if err := r.pool.QueryRow(ctx, query, studentID).Scan(&payload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, mapDatabaseError("export User-owned student data", err)
	}
	if !json.Valid(payload) {
		return nil, fmt.Errorf("User data export returned invalid JSON")
	}
	return json.RawMessage(payload), nil
}

// DeletePersonalData atomically deletes only User Service-owned records. The
// caller must first use Lessons Service's privacy API to erase learning records.
// PostgreSQL cascades the User-owned conversation and assignment graph; no
// Platform audit ledger rows are modified.
func (r *StudentRepository) DeletePersonalData(ctx context.Context, studentID int64) error {
	if r == nil || r.pool == nil || studentID <= 0 {
		return ErrInvalidInput
	}
	ctx = withStudentRLS(ctx, studentID)

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapDatabaseError("begin User student erasure", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var locked int64
	if err := tx.QueryRow(ctx, `
		SELECT id
		FROM "user".students
		WHERE id = $1
		FOR UPDATE
	`, studentID).Scan(&locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("lock student before erasure", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".audit_outbox (
			actor_type, actor_id, action, entity_type, entity_id, details
		)
		VALUES (
			'student', $1::text, 'student.privacy.erase', 'student', $1::text,
			jsonb_build_object('scope', 'user-owned-data')
		)
	`, studentID); err != nil {
		return mapDatabaseError("append student erasure audit outbox event", err)
	}

	tag, err := tx.Exec(ctx, `
		DELETE FROM "user".students
		WHERE id = $1
	`, studentID)
	if err != nil {
		return mapDatabaseError("delete User student identity", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("commit User student erasure", err)
	}
	return nil
}
