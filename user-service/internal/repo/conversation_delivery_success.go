package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

func (r *ConversationDeliveryRepository) MarkDeliverySent(ctx context.Context, deliveryID int64, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 {
		return ErrInvalidInput
	}
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать фиксацию Telegram-доставки", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var messageID, recipientStaffID int64
	var channel string
	err = tx.QueryRow(ctx, `
		UPDATE "user".conversation_message_deliveries
		SET delivery_status = 'sent', sent_at = now(), locked_at = NULL,
		    last_error_code = NULL, last_error_at = NULL, updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing' AND ($2 = 0 OR attempt_count = $2)
		RETURNING message_id, channel, COALESCE(recipient_staff_id, 0)
	`, deliveryID, attempt).Scan(&messageID, &channel, &recipientStaffID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidState
	}
	if err != nil {
		return mapDatabaseError("отметить Telegram-сообщение доставленным", err)
	}

	if channel == "curator_telegram" || channel == "curator_transfer" {
		if _, err := tx.Exec(ctx, `
			INSERT INTO "user".conversation_message_deliveries (
			    message_id, channel, recipient_staff_id, delivery_status,
			    next_attempt_at, last_notified_at
			)
			SELECT message.id, 'curator_unread_reminder', delivery.recipient_staff_id,
			       'pending',
			       now() + make_interval(mins => COALESCE(preferences.unread_message_interval_minutes, 60)),
			       now()
			FROM "user".conversation_message_deliveries delivery
			JOIN "user".conversation_messages message ON message.id = delivery.message_id
			JOIN "user".conversations conversation ON conversation.id = message.conversation_id
			JOIN "user".conversation_participants participant
			  ON participant.conversation_id = conversation.id
			 AND participant.staff_id = delivery.recipient_staff_id
			 AND participant.left_at IS NULL
			LEFT JOIN "user".staff_notification_preferences preferences
			  ON preferences.staff_id = delivery.recipient_staff_id
			WHERE delivery.id = $1
			  AND delivery.channel IN ('curator_telegram', 'curator_transfer')
			  AND delivery.recipient_staff_id IS NOT NULL
			  AND conversation.assigned_curator_staff_id = delivery.recipient_staff_id
			  AND COALESCE(preferences.unread_message_interval_minutes, 60) > 0
			  AND NOT EXISTS (
			      SELECT 1 FROM "user".conversation_message_reads read_mark
			      WHERE read_mark.message_id = message.id
			        AND read_mark.conversation_id = conversation.id
			        AND read_mark.participant_id = participant.id
			  )
			ON CONFLICT (message_id, channel) DO UPDATE SET
			    recipient_staff_id = EXCLUDED.recipient_staff_id,
			    delivery_status = 'pending',
			    next_attempt_at = EXCLUDED.next_attempt_at,
			    locked_at = NULL,
			    sent_at = NULL,
			    last_notified_at = EXCLUDED.last_notified_at,
			    last_error_code = NULL,
			    last_error_at = NULL,
			    updated_at = now()
		`, deliveryID); err != nil {
			return mapDatabaseError("запланировать повтор непрочитанного сообщения", err)
		}
	}

	if channel == "curator_unread_reminder" {
		if _, err := tx.Exec(ctx, `
			UPDATE "user".conversation_message_deliveries reminder
			SET delivery_status = CASE
			        WHEN COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM "user".staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60) > 0
			         AND EXISTS (
			             SELECT 1
			             FROM "user".conversation_messages message
			             JOIN "user".conversations conversation ON conversation.id = message.conversation_id
			             JOIN "user".conversation_participants participant
			               ON participant.conversation_id = conversation.id
			              AND participant.staff_id = reminder.recipient_staff_id
			              AND participant.left_at IS NULL
			             WHERE message.id = reminder.message_id
			               AND conversation.assigned_curator_staff_id = reminder.recipient_staff_id
			               AND NOT EXISTS (
			                   SELECT 1 FROM "user".conversation_message_reads read_mark
			                   WHERE read_mark.message_id = message.id
			                     AND read_mark.conversation_id = conversation.id
			                     AND read_mark.participant_id = participant.id
			               )
			         )
			        THEN 'pending'
			        ELSE 'cancelled'
			    END,
			    next_attempt_at = CASE
			        WHEN COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM "user".staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60) > 0
			         AND EXISTS (
			             SELECT 1
			             FROM "user".conversation_messages message
			             JOIN "user".conversations conversation ON conversation.id = message.conversation_id
			             JOIN "user".conversation_participants participant
			               ON participant.conversation_id = conversation.id
			              AND participant.staff_id = reminder.recipient_staff_id
			              AND participant.left_at IS NULL
			             WHERE message.id = reminder.message_id
			               AND conversation.assigned_curator_staff_id = reminder.recipient_staff_id
			               AND NOT EXISTS (
			                   SELECT 1 FROM "user".conversation_message_reads read_mark
			                   WHERE read_mark.message_id = message.id
			                     AND read_mark.conversation_id = conversation.id
			                     AND read_mark.participant_id = participant.id
			               )
			         )
			        THEN now() + make_interval(mins => COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM "user".staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60))
			        ELSE reminder.next_attempt_at
			    END,
			    locked_at = NULL,
			    sent_at = NULL,
			    last_notified_at = now(),
			    last_error_code = CASE
			        WHEN COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM "user".staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60) = 0 THEN 'unread_reminder_disabled'
			        ELSE NULL
			    END,
			    last_error_at = CASE
			        WHEN COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM "user".staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60) = 0 THEN now()
			        ELSE NULL
			    END,
			    updated_at = now()
			WHERE reminder.id = $1
			  AND reminder.delivery_status = 'sent'
		`, deliveryID); err != nil {
			return mapDatabaseError("перепланировать повтор непрочитанного сообщения", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать Telegram-доставку", err)
	}
	return nil
}
