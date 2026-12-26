package repository

import (
	"context"
	"errors"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
)

func (r *ConversationRepository) MarkReadForCurator(ctx context.Context, staffID, conversationID int64) (int64, error) {
	ctx = withSystemAccess(ctx)
	if staffID <= 0 || conversationID <= 0 {
		return 0, ErrInvalidInput
	}
	return r.markRead(ctx, conversationID, 0, func(ctx context.Context, tx platformpostgres.Executor) (int64, error) {
		return r.curatorParticipantTx(ctx, tx, staffID, conversationID)
	})
}

func (r *ConversationRepository) MarkReadForStudent(ctx context.Context, studentID, conversationID int64) (int64, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 || conversationID <= 0 {
		return 0, ErrInvalidInput
	}
	return r.markRead(ctx, conversationID, studentID, func(ctx context.Context, tx platformpostgres.Executor) (int64, error) {
		var participantID int64
		err := tx.QueryRow(ctx, `
			SELECT participant.id FROM conversation_participants participant
			JOIN conversations c ON c.id = participant.conversation_id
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

func (r *ConversationRepository) markRead(ctx context.Context, conversationID, studentID int64, resolve func(context.Context, platformpostgres.Executor) (int64, error)) (int64, error) {
	if r == nil || r.pool == nil {
		return 0, ErrInvalidState
	}
	var marked int64
	work := func(transactionCtx context.Context, _ platformpostgres.Executor) error {
		queryCtx := transactionCtx
		var executor platformpostgres.Executor
		var err error
		if studentID > 0 {
			queryCtx, executor, err = r.executorForStudent(transactionCtx, studentID)
		} else {
			queryCtx, executor, err = r.executorForSystem(transactionCtx)
		}
		if err != nil {
			return err
		}
		participantID, err := resolve(queryCtx, executor)
		if err != nil {
			return err
		}
		tag, err := executor.Exec(queryCtx, `
			INSERT INTO conversation_message_reads (message_id, participant_id, conversation_id)
			SELECT message.id, $2, message.conversation_id
			FROM conversation_messages message
			WHERE message.conversation_id = $1 AND message.sender_participant_id <> $2
			ON CONFLICT (message_id, participant_id) DO NOTHING
		`, conversationID, participantID)
		if err != nil {
			return mapDatabaseError("отметить сообщения прочитанными", err)
		}
		if _, err := executor.Exec(queryCtx, "UPDATE conversation_participants SET last_read_at = now() WHERE id = $1", participantID); err != nil {
			return mapDatabaseError("обновить last_read_at участника", err)
		}
		marked = tag.RowsAffected()
		return nil
	}
	var err error
	if studentID > 0 {
		err = withinPlatformTransaction(ctx, r.runtimeRunner, work)
	} else {
		if r.systemRunner == nil {
			return 0, ErrInvalidState
		}
		err = withinSystemPlatformTransaction(ctx, r.systemRunner, work)
	}
	if err != nil {
		return 0, err
	}
	return marked, nil
}

func (r *ConversationRepository) UnreadCountForCurator(ctx context.Context, staffID int64) (int64, error) {
	ctx = withSystemAccess(ctx)
	if staffID <= 0 {
		return 0, ErrInvalidInput
	}
	queryCtx, executor, err := r.executorForSystem(ctx)
	if err != nil {
		return 0, err
	}
	var count int64
	err = executor.QueryRow(queryCtx, `
		SELECT count(*)
		FROM conversations c
		JOIN conversation_participants participant
		  ON participant.conversation_id = c.id AND participant.staff_id = $1 AND participant.left_at IS NULL
		JOIN conversation_messages message ON message.conversation_id = c.id
		WHERE c.status = 'active' AND c.assigned_curator_staff_id = $1
		  AND message.sender_participant_id <> participant.id
		  AND NOT EXISTS (
		    SELECT 1 FROM conversation_message_reads read_mark
		    WHERE read_mark.message_id = message.id AND read_mark.participant_id = participant.id
		  )
		  AND EXISTS (
		    SELECT 1 FROM student_curator_assignments assignment
		    JOIN staff_accounts staff ON staff.id = assignment.curator_staff_id
		    JOIN staff_role_assignments ra ON ra.staff_id = staff.id AND ra.revoked_at IS NULL
		    JOIN staff_roles role ON role.id = ra.role_id AND role.role_code IN ('curator', 'administrator')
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
	queryCtx, executor, err := r.executorForStudent(ctx, studentID)
	if err != nil {
		return 0, err
	}
	var count int64
	err = executor.QueryRow(queryCtx, `
		SELECT count(*)
		FROM conversations c
		JOIN conversation_participants participant
		  ON participant.conversation_id = c.id AND participant.student_id = $1
		JOIN conversation_messages message ON message.conversation_id = c.id
		WHERE c.student_id = $1 AND message.sender_participant_id <> participant.id
		  AND NOT EXISTS (
		    SELECT 1 FROM conversation_message_reads read_mark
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
