package repository

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

func (r *ConversationRepository) MarkReadForCurator(ctx context.Context, staffID, conversationID int64) (int64, error) {
	ctx = withSystemAccess(ctx)
	if staffID <= 0 || conversationID <= 0 {
		return 0, ErrInvalidInput
	}
	return r.markRead(ctx, conversationID, func(ctx context.Context, tx pgx.Tx) (int64, error) {
		return r.curatorParticipantTx(ctx, tx, staffID, conversationID)
	})
}

func (r *ConversationRepository) MarkReadForStudent(ctx context.Context, studentID, conversationID int64) (int64, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 || conversationID <= 0 {
		return 0, ErrInvalidInput
	}
	return r.markRead(ctx, conversationID, func(ctx context.Context, tx pgx.Tx) (int64, error) {
		var participantID int64
		err := tx.QueryRow(ctx, `
			SELECT participant.id FROM "user".conversation_participants participant
			JOIN "user".conversations c ON c.id = participant.conversation_id
			WHERE c.id = $1 AND c.student_id = $2 AND participant.student_id = $2
		`, conversationID, studentID).Scan(&participantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		if err != nil {
			return 0, mapDatabaseError("проверить участника-ученика", err)
		}
		return participantID, nil
	})
}

func (r *ConversationRepository) markRead(ctx context.Context, conversationID int64, resolve func(context.Context, pgx.Tx) (int64, error)) (int64, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, mapDatabaseError("начать отметку прочтения", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	participantID, err := resolve(ctx, tx)
	if err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO "user".conversation_message_reads (message_id, participant_id, conversation_id)
		SELECT message.id, $2, message.conversation_id
		FROM "user".conversation_messages message
		WHERE message.conversation_id = $1 AND message.sender_participant_id <> $2
		ON CONFLICT (message_id, participant_id) DO NOTHING
	`, conversationID, participantID)
	if err != nil {
		return 0, mapDatabaseError("отметить сообщения прочитанными", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE \"user\".conversation_participants SET last_read_at = now() WHERE id = $1", participantID); err != nil {
		return 0, mapDatabaseError("обновить last_read_at участника", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapDatabaseError("зафиксировать отметку прочтения", err)
	}
	return tag.RowsAffected(), nil
}

func (r *ConversationRepository) UnreadCountForCurator(ctx context.Context, staffID int64) (int64, error) {
	ctx = withSystemAccess(ctx)
	if staffID <= 0 {
		return 0, ErrInvalidInput
	}
	var count int64
	err := r.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM "user".conversations c
		JOIN "user".conversation_participants participant
		  ON participant.conversation_id = c.id AND participant.staff_id = $1 AND participant.left_at IS NULL
		JOIN "user".conversation_messages message ON message.conversation_id = c.id
		WHERE c.status = 'active' AND c.assigned_curator_staff_id = $1
		  AND message.sender_participant_id <> participant.id
		  AND NOT EXISTS (
		    SELECT 1 FROM "user".conversation_message_reads read_mark
		    WHERE read_mark.message_id = message.id AND read_mark.participant_id = participant.id
		  )
		  AND EXISTS (
		    SELECT 1 FROM "user".student_curator_assignments assignment
		    JOIN "user".staff_accounts staff ON staff.id = assignment.curator_staff_id
		    JOIN "user".staff_role_assignments ra ON ra.staff_id = staff.id AND ra.revoked_at IS NULL
		    JOIN "user".staff_roles role ON role.id = ra.role_id AND role.role_code IN ('curator', 'administrator')
		    WHERE assignment.student_id = c.student_id AND assignment.curator_staff_id = $1
		      AND assignment.status = 'active' AND staff.account_status = 'active'
		  )
	`, staffID).Scan(&count)
	if err != nil {
		return 0, mapDatabaseError("получить непрочитанные сообщения куратора", err)
	}
	return count, nil
}

func (r *ConversationRepository) UnreadCountForStudent(ctx context.Context, studentID int64) (int64, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return 0, ErrInvalidInput
	}
	var count int64
	err := r.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM "user".conversations c
		JOIN "user".conversation_participants participant
		  ON participant.conversation_id = c.id AND participant.student_id = $1
		JOIN "user".conversation_messages message ON message.conversation_id = c.id
		WHERE c.student_id = $1 AND message.sender_participant_id <> participant.id
		  AND NOT EXISTS (
		    SELECT 1 FROM "user".conversation_message_reads read_mark
		    WHERE read_mark.message_id = message.id AND read_mark.participant_id = participant.id
		  )
	`, studentID).Scan(&count)
	if err != nil {
		return 0, mapDatabaseError("получить непрочитанные сообщения ученика", err)
	}
	return count, nil
}

func normalizeConversationLimit(limit int) int {
	if limit <= 0 || limit > 100 {
		return 50
	}
	return limit
}
