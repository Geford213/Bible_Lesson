package repository

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *ConversationRepository) ListForCurator(ctx context.Context, curatorStaffID int64) ([]domain.ConversationSummary, error) {
	ctx = withSystemAccess(ctx)
	if curatorStaffID <= 0 {
		return nil, ErrInvalidInput
	}
	queryCtx, executor, err := r.executorForSystem(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := executor.Query(queryCtx, `
		SELECT c.id, c.student_id,
		       COALESCE(NULLIF(BTRIM(student.staff_label), ''), NULLIF(BTRIM(student.preferred_name), ''), student.display_name),
		       c.status, c.updated_at,
		       last_message.id, last_message.sender_participant_id,
		       CASE WHEN last_sender.student_id IS NOT NULL THEN 'student' ELSE 'curator' END,
		       last_message.message_type, last_message.body_text, last_message.created_at,
		       last_message.delivery_status, last_message.last_error_code,
		       (SELECT count(*) FROM conversation_messages unread_message
		        WHERE unread_message.conversation_id = c.id
		          AND unread_message.sender_participant_id <> participant.id
		          AND NOT EXISTS (
		            SELECT 1 FROM conversation_message_reads read_mark
		            WHERE read_mark.message_id = unread_message.id AND read_mark.participant_id = participant.id
		          ))
		FROM conversations c
		JOIN students student ON student.id = c.student_id
		JOIN conversation_participants participant
		  ON participant.conversation_id = c.id AND participant.staff_id = $1 AND participant.left_at IS NULL
		LEFT JOIN LATERAL (
			SELECT message.id, message.sender_participant_id, message.message_type,
			       message.body_text, message.created_at, delivery.delivery_status,
			       delivery.last_error_code
			FROM conversation_messages message
			LEFT JOIN conversation_message_deliveries delivery
			  ON delivery.message_id = message.id AND delivery.channel = 'telegram'
			WHERE message.conversation_id = c.id
			ORDER BY message.created_at DESC, message.id DESC LIMIT 1
		) last_message ON TRUE
		LEFT JOIN conversation_participants last_sender ON last_sender.id = last_message.sender_participant_id
		WHERE c.status = 'active' AND c.assigned_curator_staff_id = $1
		  AND EXISTS (
		    SELECT 1 FROM student_curator_assignments assignment
		    JOIN staff_accounts staff ON staff.id = assignment.curator_staff_id
		    JOIN staff_role_assignments ra ON ra.staff_id = staff.id AND ra.revoked_at IS NULL
		    JOIN staff_roles role ON role.id = ra.role_id AND role.role_code IN ('curator', 'administrator')
		    WHERE assignment.student_id = c.student_id AND assignment.curator_staff_id = $1
		      AND assignment.status = 'active' AND staff.account_status = 'active'
		  )
		ORDER BY COALESCE(last_message.created_at, c.updated_at) DESC, c.id DESC
	`, curatorStaffID)
	if err != nil {
		return nil, mapDatabaseError("получить диалоги куратора", err)
	}
	defer rows.Close()
	result := make([]domain.ConversationSummary, 0)
	for rows.Next() {
		var item domain.ConversationSummary
		var lastID, lastSenderID pgtype.Int8
		var senderType, messageType, body, deliveryStatus, deliveryError pgtype.Text
		var lastAt pgtype.Timestamptz
		if err := rows.Scan(&item.ID, &item.StudentID, &item.StudentDisplayName, &item.Status, &item.LastActivityAt,
			&lastID, &lastSenderID, &senderType, &messageType, &body, &lastAt,
			&deliveryStatus, &deliveryError, &item.UnreadCount); err != nil {
			return nil, mapDatabaseError("прочитать диалог куратора", err)
		}
		if lastID.Valid {
			last := domain.ConversationMessage{
				ID: lastID.Int64, ConversationID: item.ID, SenderParticipantID: lastSenderID.Int64,
				SenderType: senderType.String, MessageType: messageType.String, CreatedAt: lastAt.Time,
			}
			if body.Valid {
				value := body.String
				last.BodyText = &value
			}
			if deliveryStatus.Valid {
				last.DeliveryStatus = deliveryStatus.String
			}
			if deliveryError.Valid {
				value := deliveryError.String
				last.DeliveryErrorCode = &value
			}
			item.LastMessage = &last
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти диалоги куратора", err)
	}
	return result, nil
}

func (r *ConversationRepository) curatorParticipantTx(ctx context.Context, tx platformpostgres.Executor, staffID, conversationID int64) (int64, error) {
	// Reject guessed conversation IDs before locking the student's row. The
	// same predicate is checked again after the lock to serialize this access
	// with assignment transfers.
	var authorized bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM conversations c
			JOIN student_curator_assignments assignment
			  ON assignment.student_id = c.student_id
			 AND assignment.curator_staff_id = $2
			 AND assignment.status = 'active'
			JOIN staff_accounts staff
			  ON staff.id = assignment.curator_staff_id
			 AND staff.account_status = 'active'
			JOIN staff_role_assignments ra
			  ON ra.staff_id = staff.id AND ra.revoked_at IS NULL
			JOIN staff_roles role
			  ON role.id = ra.role_id AND role.role_code IN ('curator', 'administrator')
			JOIN conversation_participants participant
			  ON participant.conversation_id = c.id
			 AND participant.staff_id = $2
			 AND participant.left_at IS NULL
			WHERE c.id = $1
			  AND c.status = 'active'
			  AND c.assigned_curator_staff_id = $2
		)
	`, conversationID, staffID).Scan(&authorized); err != nil {
		return 0, mapDatabaseError("предварительно проверить доступ к диалогу куратора", err)
	}
	if !authorized {
		return 0, ErrNotFound
	}

	var studentID int64
	if err := tx.QueryRow(ctx, "SELECT student_id FROM conversations WHERE id = $1", conversationID).Scan(&studentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, mapDatabaseError("найти диалог", err)
	}
	if err := tx.QueryRow(ctx, "SELECT id FROM students WHERE id = $1 FOR UPDATE", studentID).Scan(&studentID); err != nil {
		return 0, mapDatabaseError("заблокировать ученика перед доступом к диалогу", err)
	}
	var participantID int64
	err := tx.QueryRow(ctx, `
		SELECT participant.id
		FROM conversations c
		JOIN student_curator_assignments assignment
		  ON assignment.student_id = c.student_id AND assignment.curator_staff_id = $2 AND assignment.status = 'active'
		JOIN staff_accounts staff ON staff.id = assignment.curator_staff_id AND staff.account_status = 'active'
		JOIN staff_role_assignments ra ON ra.staff_id = staff.id AND ra.revoked_at IS NULL
		JOIN staff_roles role ON role.id = ra.role_id AND role.role_code IN ('curator', 'administrator')
		JOIN conversation_participants participant
		  ON participant.conversation_id = c.id AND participant.staff_id = $2 AND participant.left_at IS NULL
		WHERE c.id = $1 AND c.student_id = $3
		  AND c.status = 'active' AND c.assigned_curator_staff_id = $2
		FOR UPDATE OF c, assignment
	`, conversationID, staffID, studentID).Scan(&participantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, mapDatabaseError("проверить текущий доступ к диалогу", err)
	}
	return participantID, nil
}

func (r *ConversationRepository) ListMessagesForCurator(ctx context.Context, staffID, conversationID, beforeID int64, limit int) ([]domain.ConversationMessage, error) {
	ctx = withSystemAccess(ctx)
	if staffID <= 0 || conversationID <= 0 || beforeID < 0 {
		return nil, ErrInvalidInput
	}
	if r == nil || r.pool == nil || r.systemRunner == nil {
		return nil, ErrInvalidState
	}
	var messages []domain.ConversationMessage
	err := withinSystemPlatformTransaction(ctx, r.systemRunner, func(transactionCtx context.Context, _ platformpostgres.Executor) error {
		queryCtx, executor, err := r.executorForSystem(transactionCtx)
		if err != nil {
			return err
		}
		if _, err := r.curatorParticipantTx(queryCtx, executor, staffID, conversationID); err != nil {
			return err
		}
		value, err := listConversationMessagesTx(queryCtx, executor, conversationID, beforeID, normalizeConversationLimit(limit))
		if err != nil {
			return err
		}
		messages = value
		return nil
	})
	if err != nil {
		return nil, err
	}
	return messages, nil
}

func (r *ConversationRepository) ListMessagesForStudent(ctx context.Context, studentID, conversationID, beforeID int64, limit int) ([]domain.ConversationMessage, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 || conversationID <= 0 || beforeID < 0 {
		return nil, ErrInvalidInput
	}
	var messages []domain.ConversationMessage
	err := withinPlatformTransaction(ctx, r.transactionRunner(ctx), func(transactionCtx context.Context, _ platformpostgres.Executor) error {
		queryCtx, executor, err := r.executorForStudent(transactionCtx, studentID)
		if err != nil {
			return err
		}
		var participantID int64
		err = executor.QueryRow(queryCtx, `
			SELECT participant.id
			FROM conversation_participants participant
			JOIN conversations c ON c.id = participant.conversation_id
			WHERE c.id = $1 AND c.student_id = $2 AND participant.student_id = $2
		`, conversationID, studentID).Scan(&participantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return mapDatabaseError("проверить владельца истории", err)
		}
		value, err := listConversationMessagesTx(queryCtx, executor, conversationID, beforeID, normalizeConversationLimit(limit))
		if err != nil {
			return err
		}
		messages = value
		_ = participantID
		return nil
	})
	if err != nil {
		return nil, err
	}
	return messages, nil
}

func listConversationMessagesTx(ctx context.Context, tx platformpostgres.Executor, conversationID, beforeID int64, limit int) ([]domain.ConversationMessage, error) {
	rows, err := tx.Query(ctx, `
		SELECT message.id, message.conversation_id, message.sender_participant_id,
		       CASE WHEN sender.student_id IS NOT NULL THEN 'student' ELSE 'curator' END,
		       message.message_type, message.body_text, message.created_at,
		       COALESCE(delivery.delivery_status, ''),
		       NULLIF(delivery.last_error_code, '')
		FROM conversation_messages message
		JOIN conversation_participants sender ON sender.id = message.sender_participant_id
		LEFT JOIN conversation_message_deliveries delivery
		  ON delivery.message_id = message.id AND delivery.channel = 'telegram'
		WHERE message.conversation_id = $1
		  AND ($3 = 0 OR (message.created_at, message.id) < (
		    SELECT cursor_message.created_at, cursor_message.id
		    FROM conversation_messages cursor_message
		    WHERE cursor_message.id = $3 AND cursor_message.conversation_id = $1
		  ))
		ORDER BY message.created_at DESC, message.id DESC
		LIMIT $2
	`, conversationID, limit, beforeID)
	if err != nil {
		return nil, mapDatabaseError("получить историю сообщений", err)
	}
	defer rows.Close()
	result := make([]domain.ConversationMessage, 0)
	for rows.Next() {
		var message domain.ConversationMessage
		var body, deliveryStatus, deliveryError pgtype.Text
		if err := rows.Scan(&message.ID, &message.ConversationID, &message.SenderParticipantID,
			&message.SenderType, &message.MessageType, &body, &message.CreatedAt,
			&deliveryStatus, &deliveryError); err != nil {
			return nil, mapDatabaseError("прочитать сообщение", err)
		}
		if body.Valid {
			value := body.String
			message.BodyText = &value
		}
		if deliveryStatus.Valid {
			message.DeliveryStatus = deliveryStatus.String
		}
		if deliveryError.Valid {
			value := deliveryError.String
			message.DeliveryErrorCode = &value
		}
		result = append(result, message)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти историю сообщений", err)
	}
	return result, nil
}
