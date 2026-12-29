package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
)

func (r *ConversationRepository) CreateStudentMessage(ctx context.Context, params domain.CreateStudentConversationMessageParams) (domain.ConversationMessage, error) {
	ctx = withSystemAccess(withStudentRLS(ctx, params.StudentID))
	body := strings.TrimSpace(params.BodyText)
	if params.StudentID <= 0 || params.TelegramChatID <= 0 || params.TelegramMessageID <= 0 || body == "" {
		return domain.ConversationMessage{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.ConversationMessage{}, mapDatabaseError("начать сохранение сообщения ученика", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	telegramID, err := lockActiveStudent(ctx, tx, params.StudentID)
	if err != nil {
		return domain.ConversationMessage{}, err
	}
	if telegramID != params.TelegramChatID {
		return domain.ConversationMessage{}, ErrInvalidState
	}
	if err := assignSupportCoordinatorTx(ctx, tx, params.StudentID); err != nil {
		return domain.ConversationMessage{}, err
	}
	conversation, studentParticipantID, _, err := getOrCreateConversationTx(ctx, tx, params.StudentID)
	if err != nil {
		return domain.ConversationMessage{}, err
	}
	var message domain.ConversationMessage
	message.SenderType, message.MessageType, message.BodyText = "student", "text", &body
	err = tx.QueryRow(ctx, `
		INSERT INTO "user".conversation_messages
			(conversation_id, sender_participant_id, message_type, body_text, telegram_chat_id, telegram_message_id)
		VALUES ($1, $2, 'text', $3, $4, $5)
		ON CONFLICT (telegram_chat_id, telegram_message_id)
		WHERE telegram_chat_id IS NOT NULL AND telegram_message_id IS NOT NULL
		DO NOTHING
		RETURNING id, created_at
	`, conversation.ID, studentParticipantID, body, params.TelegramChatID, params.TelegramMessageID).Scan(&message.ID, &message.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		var existingConversationID, existingSenderID int64
		err = tx.QueryRow(ctx, `
			SELECT id, conversation_id, sender_participant_id, created_at
			FROM "user".conversation_messages
			WHERE telegram_chat_id = $1 AND telegram_message_id = $2
		`, params.TelegramChatID, params.TelegramMessageID).Scan(&message.ID, &existingConversationID, &existingSenderID, &message.CreatedAt)
		if err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("прочитать ранее сохранённое сообщение", err)
		}
		if existingConversationID != conversation.ID || existingSenderID != studentParticipantID {
			return domain.ConversationMessage{}, ErrConflict
		}
		message.Replayed = true
	} else if err != nil {
		return domain.ConversationMessage{}, mapDatabaseError("сохранить сообщение ученика", err)
	} else {
		if _, err := tx.Exec(ctx, "UPDATE \"user\".conversations SET updated_at = now() WHERE id = $1", conversation.ID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("обновить активность диалога", err)
		}
		// Сообщение и намерение уведомить назначенного куратора фиксируются атомарно.
		if _, err := tx.Exec(ctx, `
			INSERT INTO "user".conversation_message_deliveries
				(message_id, channel, recipient_staff_id, delivery_status, next_attempt_at)
			VALUES ($1, 'curator_telegram', NULLIF($2, 0), 'pending', now())
			ON CONFLICT (message_id, channel) DO NOTHING
		`, message.ID, conversation.AssignedCuratorStaffID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("создать задачу уведомления куратора", err)
		}
		if err := enqueueAdminStudentMessageNotificationDeliveriesTx(ctx, tx, params.StudentID, conversation.ID, message.ID); err != nil {
			return domain.ConversationMessage{}, err
		}
		if err := scheduleResponseWaitTasksTx(
			ctx, tx, conversation.ID, message.ID, conversation.AssignedCuratorStaffID,
			params.FirstReminderAfter, params.SecondReminderAfter, params.EscalationAfter,
		); err != nil {
			return domain.ConversationMessage{}, err
		}
	}
	message.ConversationID, message.SenderParticipantID = conversation.ID, studentParticipantID
	if err := tx.Commit(ctx); err != nil {
		return domain.ConversationMessage{}, mapDatabaseError("зафиксировать сообщение ученика", err)
	}
	return message, nil
}

func (r *ConversationRepository) CreateStudentMiniAppMessage(
	ctx context.Context,
	params domain.CreateStudentMiniAppConversationMessageParams,
) (domain.ConversationMessage, error) {
	ctx = withSystemAccess(withStudentRLS(ctx, params.StudentID))
	body := strings.TrimSpace(params.BodyText)
	clientMessageID := strings.TrimSpace(params.ClientMessageID)
	if params.StudentID <= 0 || params.ConversationID <= 0 ||
		clientMessageID == "" || len(clientMessageID) > 128 || body == "" {
		return domain.ConversationMessage{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.ConversationMessage{}, mapDatabaseError("начать сохранение сообщения Mini App", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := lockActiveStudent(ctx, tx, params.StudentID); err != nil {
		return domain.ConversationMessage{}, err
	}
	if err := assignSupportCoordinatorTx(ctx, tx, params.StudentID); err != nil {
		return domain.ConversationMessage{}, err
	}
	conversation, studentParticipantID, _, err := getOrCreateConversationTx(ctx, tx, params.StudentID)
	if err != nil {
		return domain.ConversationMessage{}, err
	}
	if conversation.ID != params.ConversationID {
		return domain.ConversationMessage{}, ErrNotFound
	}

	var message domain.ConversationMessage
	message.SenderType, message.MessageType, message.BodyText = "student", "text", &body
	err = tx.QueryRow(ctx, `
		INSERT INTO "user".conversation_messages
			(conversation_id, sender_participant_id, message_type, body_text, client_message_id)
		VALUES ($1, $2, 'text', $3, $4)
		ON CONFLICT (conversation_id, sender_participant_id, client_message_id)
		WHERE client_message_id IS NOT NULL
		DO NOTHING
		RETURNING id, created_at
	`, conversation.ID, studentParticipantID, body, clientMessageID).Scan(&message.ID, &message.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		var existingConversationID, existingSenderID int64
		var existingBody string
		err = tx.QueryRow(ctx, `
			SELECT id, conversation_id, sender_participant_id, body_text, created_at
			FROM "user".conversation_messages
			WHERE conversation_id = $1 AND sender_participant_id = $2 AND client_message_id = $3
		`, conversation.ID, studentParticipantID, clientMessageID).Scan(
			&message.ID, &existingConversationID, &existingSenderID, &existingBody, &message.CreatedAt,
		)
		if err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("прочитать повторное сообщение Mini App", err)
		}
		if existingConversationID != conversation.ID || existingSenderID != studentParticipantID || existingBody != body {
			return domain.ConversationMessage{}, ErrConflict
		}
		message.Replayed = true
	} else if err != nil {
		return domain.ConversationMessage{}, mapDatabaseError("сохранить сообщение Mini App", err)
	} else {
		if _, err := tx.Exec(ctx, `UPDATE "user".conversations SET updated_at = now() WHERE id = $1`, conversation.ID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("обновить активность диалога", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO "user".conversation_message_deliveries
				(message_id, channel, recipient_staff_id, delivery_status, next_attempt_at)
			VALUES ($1, 'curator_telegram', NULLIF($2, 0), 'pending', now())
			ON CONFLICT (message_id, channel) DO NOTHING
		`, message.ID, conversation.AssignedCuratorStaffID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("создать задачу уведомления куратора", err)
		}
		if err := enqueueAdminStudentMessageNotificationDeliveriesTx(ctx, tx, params.StudentID, conversation.ID, message.ID); err != nil {
			return domain.ConversationMessage{}, err
		}
		if err := scheduleResponseWaitTasksTx(
			ctx, tx, conversation.ID, message.ID, conversation.AssignedCuratorStaffID,
			params.FirstReminderAfter, params.SecondReminderAfter, params.EscalationAfter,
		); err != nil {
			return domain.ConversationMessage{}, err
		}
	}
	message.ConversationID, message.SenderParticipantID = conversation.ID, studentParticipantID
	if err := tx.Commit(ctx); err != nil {
		return domain.ConversationMessage{}, mapDatabaseError("зафиксировать сообщение Mini App", err)
	}
	return message, nil
}

func enqueueAdminStudentMessageNotificationDeliveriesTx(
	ctx context.Context,
	tx pgx.Tx,
	studentID, conversationID, messageID int64,
) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO "user".staff_event_notification_deliveries
			(event_type, student_id, conversation_id, message_id, recipient_staff_id)
		SELECT 'student_message_received', $1, $2, $3, staff.id
		FROM "user".staff_accounts staff
		JOIN "user".staff_role_assignments role_assignment
		  ON role_assignment.staff_id = staff.id AND role_assignment.revoked_at IS NULL
		JOIN "user".staff_roles role
		  ON role.id = role_assignment.role_id AND role.role_code = 'administrator'
		WHERE staff.account_status = 'active'
		  AND staff.id <> COALESCE((
		      SELECT conversation.assigned_curator_staff_id
		      FROM "user".conversations conversation
		      WHERE conversation.id = $2
		  ), 0)
		ON CONFLICT DO NOTHING
	`, studentID, conversationID, messageID)
	if err != nil {
		return mapDatabaseError("создать уведомления администраторам о сообщении ученика", err)
	}
	return nil
}

func scheduleResponseWaitTasksTx(
	ctx context.Context,
	tx pgx.Tx,
	conversationID, messageID, curatorStaffID int64,
	firstReminderAfter, secondReminderAfter, escalationAfter time.Duration,
) error {
	if firstReminderAfter <= 0 ||
		secondReminderAfter <= firstReminderAfter ||
		escalationAfter <= secondReminderAfter {
		firstReminderAfter = 4 * time.Hour
		secondReminderAfter = 24 * time.Hour
		escalationAfter = 48 * time.Hour
	}

	var waitID int64
	var generation int
	err := tx.QueryRow(ctx, `
		INSERT INTO "user".conversation_response_waits (
			conversation_id, student_message_id, curator_staff_id, generation,
			opened_at, first_reminder_at, second_reminder_at, escalation_at
		)
		VALUES (
			$1, $2, NULLIF($3, 0), 1, now(),
			now() + ($4::double precision * interval '1 second'),
			now() + ($5::double precision * interval '1 second'),
			now() + ($6::double precision * interval '1 second')
		)
		ON CONFLICT (conversation_id) DO UPDATE SET
			student_message_id = EXCLUDED.student_message_id,
			curator_staff_id = EXCLUDED.curator_staff_id,
			generation = conversation_response_waits.generation + 1,
			opened_at = EXCLUDED.opened_at,
			first_reminder_at = EXCLUDED.first_reminder_at,
			second_reminder_at = EXCLUDED.second_reminder_at,
			escalation_at = EXCLUDED.escalation_at,
			responded_at = NULL,
			updated_at = now()
		RETURNING id, generation
	`, conversationID, messageID, curatorStaffID,
		firstReminderAfter.Seconds(), secondReminderAfter.Seconds(), escalationAfter.Seconds(),
	).Scan(&waitID, &generation)
	if err != nil {
		return mapDatabaseError("создать состояние ожидания ответа", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE "user".conversation_message_deliveries
		SET delivery_status = CASE
		        WHEN channel IN ('curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'admin_escalation')
		         AND delivery_status IN ('pending', 'processing', 'retry', 'failed')
		        THEN 'cancelled'
		        ELSE delivery_status
		    END,
		    locked_at = CASE
		        WHEN channel IN ('curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'admin_escalation')
		         AND delivery_status IN ('pending', 'processing', 'retry', 'failed')
		        THEN NULL
		        ELSE locked_at
		    END,
		    response_wait_id = NULL,
		    response_wait_generation = NULL,
		    updated_at = now()
		WHERE response_wait_id = $1 AND response_wait_generation <> $2
		`, waitID, generation); err != nil {
		return mapDatabaseError("отменить старое поколение напоминаний", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".conversation_message_deliveries
			(message_id, channel, recipient_staff_id, delivery_status, next_attempt_at,
			 response_wait_id, response_wait_generation)
		SELECT wait.student_message_id, task.channel, wait.curator_staff_id, 'pending', task.due_at,
		       wait.id, wait.generation
		FROM "user".conversation_response_waits wait
		CROSS JOIN LATERAL (VALUES
			('curator_reminder_4h'::text, wait.first_reminder_at),
			('curator_reminder_24h'::text, wait.second_reminder_at)
		) AS task(channel, due_at)
		WHERE wait.id = $1 AND wait.generation = $2
		ON CONFLICT DO NOTHING
	`, waitID, generation); err != nil {
		return mapDatabaseError("запланировать напоминания куратора", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".conversation_message_deliveries
			(message_id, channel, recipient_staff_id, delivery_status, next_attempt_at,
			 response_wait_id, response_wait_generation)
		SELECT wait.student_message_id, 'admin_escalation', admin.staff_id, 'pending',
		       wait.escalation_at, wait.id, wait.generation
		FROM "user".conversation_response_waits wait
		LEFT JOIN LATERAL (
			SELECT staff.id AS staff_id
			FROM "user".staff_accounts staff
			JOIN "user".staff_role_assignments assignment ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
			JOIN "user".staff_roles role ON role.id = assignment.role_id AND role.role_code = 'administrator'
			WHERE staff.account_status = 'active' AND staff.telegram_id IS NOT NULL
			ORDER BY staff.created_at ASC, staff.id ASC
			LIMIT 1
		) admin ON TRUE
		WHERE wait.id = $1 AND wait.generation = $2
		ON CONFLICT DO NOTHING
	`, waitID, generation); err != nil {
		return mapDatabaseError("запланировать эскалацию администратора", err)
	}
	return nil
}

// createCuratorMessageTx writes a curator reply and its Telegram outbox record
// using the caller's transaction. clientMessageID provides idempotency for
// automated review feedback without coupling User Service to Lessons attempts.
func (r *ConversationRepository) createCuratorMessageTx(
	ctx context.Context,
	tx pgx.Tx,
	staffID, conversationID int64,
	bodyText string,
	clientMessageIDs ...string,
) (domain.ConversationMessage, error) {
	body := strings.TrimSpace(bodyText)
	if staffID <= 0 || conversationID <= 0 || body == "" {
		return domain.ConversationMessage{}, ErrInvalidInput
	}
	clientMessageID := ""
	if len(clientMessageIDs) > 0 {
		clientMessageID = strings.TrimSpace(clientMessageIDs[0])
	}
	if len(clientMessageID) > 128 {
		return domain.ConversationMessage{}, ErrInvalidInput
	}
	participantID, err := r.curatorParticipantTx(ctx, tx, staffID, conversationID)
	if err != nil {
		return domain.ConversationMessage{}, err
	}
	var message domain.ConversationMessage
	if clientMessageID != "" {
		err = tx.QueryRow(ctx, `
			INSERT INTO "user".conversation_messages
				(conversation_id, sender_participant_id, message_type, body_text, client_message_id)
			VALUES ($1, $2, 'text', $3, $4)
			ON CONFLICT (conversation_id, sender_participant_id, client_message_id)
			WHERE client_message_id IS NOT NULL
			DO NOTHING
			RETURNING id, created_at
		`, conversationID, participantID, body, clientMessageID).Scan(&message.ID, &message.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			var existingBody string
			err = tx.QueryRow(ctx, `
				SELECT id, body_text, created_at
				FROM "user".conversation_messages
				WHERE conversation_id = $1 AND sender_participant_id = $2 AND client_message_id = $3
			`, conversationID, participantID, clientMessageID).Scan(&message.ID, &existingBody, &message.CreatedAt)
			if err != nil {
				return domain.ConversationMessage{}, mapDatabaseError("read replayed curator review feedback", err)
			}
			if existingBody != body {
				return domain.ConversationMessage{}, ErrConflict
			}
			message.Replayed = true
		} else if err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("save idempotent curator reply", err)
		}
	} else {
		err = tx.QueryRow(ctx, `
			INSERT INTO "user".conversation_messages (conversation_id, sender_participant_id, message_type, body_text)
			VALUES ($1, $2, 'text', $3)
			RETURNING id, created_at
		`, conversationID, participantID, body).Scan(&message.ID, &message.CreatedAt)
		if err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("save curator reply", err)
		}
	}
	if !message.Replayed {
		if _, err := tx.Exec(ctx, `UPDATE "user".conversations SET updated_at = now() WHERE id = $1`, conversationID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("update conversation activity", err)
		}
		var recipientChatID int64
		if err := tx.QueryRow(ctx, `
			SELECT student.telegram_id
			FROM "user".conversations conversation
			JOIN "user".students student ON student.id = conversation.student_id
			WHERE conversation.id = $1
		`, conversationID).Scan(&recipientChatID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("get Telegram chat ID for curator reply", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO "user".conversation_message_deliveries
				(message_id, channel, recipient_chat_id, delivery_status, next_attempt_at)
			VALUES ($1, 'telegram', $2, 'pending', now())
			ON CONFLICT (message_id, channel) DO NOTHING
		`, message.ID, recipientChatID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("enqueue curator reply for Telegram delivery", err)
		}
	}
	message.ConversationID, message.SenderParticipantID = conversationID, participantID
	message.SenderType, message.MessageType, message.BodyText = "curator", "text", &body
	if !message.Replayed {
		message.DeliveryStatus = "pending"
	} else {
		_ = tx.QueryRow(ctx, `
			SELECT delivery_status
			FROM "user".conversation_message_deliveries
			WHERE message_id = $1 AND channel = 'telegram'
		`, message.ID).Scan(&message.DeliveryStatus)
	}
	return message, nil
}

func (r *ConversationRepository) SendCuratorMessage(ctx context.Context, staffID, conversationID int64, bodyText string) (domain.ConversationMessage, error) {
	return r.SendCuratorMessageIdempotent(ctx, staffID, conversationID, bodyText, "")
}

func (r *ConversationRepository) SendCuratorMessageIdempotent(ctx context.Context, staffID, conversationID int64, bodyText, clientMessageID string) (domain.ConversationMessage, error) {
	ctx = withSystemAccess(ctx)
	body := strings.TrimSpace(bodyText)
	if staffID <= 0 || conversationID <= 0 || body == "" {
		return domain.ConversationMessage{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.ConversationMessage{}, mapDatabaseError("begin curator reply", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	message, err := r.createCuratorMessageTx(ctx, tx, staffID, conversationID, body, clientMessageID)
	if err != nil {
		return domain.ConversationMessage{}, err
	}
	if !message.Replayed {
		if _, err := tx.Exec(ctx, `
			UPDATE "user".conversation_response_waits
			SET responded_at = now(), updated_at = now()
			WHERE conversation_id = $1 AND responded_at IS NULL
		`, conversationID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("close student response wait", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE "user".conversation_message_deliveries delivery
			SET delivery_status = 'cancelled', locked_at = NULL, updated_at = now()
			FROM "user".conversation_response_waits wait
			WHERE wait.conversation_id = $1 AND delivery.response_wait_id = wait.id
			  AND delivery.response_wait_generation = wait.generation
			  AND delivery.channel IN ('curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'admin_escalation')
			  AND delivery.delivery_status IN ('pending', 'processing', 'retry', 'failed')
		`, conversationID); err != nil {
			return domain.ConversationMessage{}, mapDatabaseError("cancel curator reminders after reply", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ConversationMessage{}, mapDatabaseError("commit curator reply", err)
	}
	return message, nil
}
