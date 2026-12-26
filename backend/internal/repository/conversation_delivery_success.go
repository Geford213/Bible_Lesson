package repository

import (
	"context"
	"errors"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
)

func (r *ConversationDeliveryRepository) MarkDeliverySent(ctx context.Context, deliveryID int64) error {
	if r == nil || r.pool == nil || r.runner == nil {
		return ErrInvalidState
	}
	if deliveryID <= 0 {
		return ErrInvalidInput
	}
	if err := validateSystemWorkerTransactionContext(ctx); err != nil {
		return err
	}
	return withinPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		return r.markDeliverySentTx(transactionCtx, executor, deliveryID)
	})
}

func (r *ConversationDeliveryRepository) markDeliverySentTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	deliveryID int64,
) error {
	var err error
	var messageID, recipientStaffID int64
	var channel string
	err = tx.QueryRow(ctx, `
		UPDATE conversation_message_deliveries
		SET delivery_status = 'sent', sent_at = now(), locked_at = NULL,
		    last_error_code = NULL, last_error_at = NULL, updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing'
		RETURNING message_id, channel, COALESCE(recipient_staff_id, 0)
	`, deliveryID).Scan(&messageID, &channel, &recipientStaffID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidState
	}
	if err != nil {
		return mapDatabaseError("отметить Telegram-сообщение доставленным", err)
	}

	if channel == "curator_telegram" || channel == "curator_transfer" {
		if _, err := tx.Exec(ctx, `
			INSERT INTO conversation_message_deliveries (
			    message_id, channel, recipient_staff_id, delivery_status,
			    next_attempt_at, last_notified_at
			)
			SELECT message.id, 'curator_unread_reminder', delivery.recipient_staff_id,
			       'pending',
			       now() + make_interval(mins => COALESCE(preferences.unread_message_interval_minutes, 60)),
			       now()
			FROM conversation_message_deliveries delivery
			JOIN conversation_messages message ON message.id = delivery.message_id
			JOIN conversations conversation ON conversation.id = message.conversation_id
			JOIN conversation_participants participant
			  ON participant.conversation_id = conversation.id
			 AND participant.staff_id = delivery.recipient_staff_id
			 AND participant.left_at IS NULL
			LEFT JOIN staff_notification_preferences preferences
			  ON preferences.staff_id = delivery.recipient_staff_id
			WHERE delivery.id = $1
			  AND delivery.channel IN ('curator_telegram', 'curator_transfer')
			  AND delivery.recipient_staff_id IS NOT NULL
			  AND conversation.assigned_curator_staff_id = delivery.recipient_staff_id
			  AND COALESCE(preferences.unread_message_interval_minutes, 60) > 0
			  AND NOT EXISTS (
			      SELECT 1 FROM conversation_message_reads read_mark
			      WHERE read_mark.message_id = message.id
			        AND read_mark.conversation_id = conversation.id
			        AND read_mark.participant_id = participant.id
			  )
			ON CONFLICT (message_id, channel) DO UPDATE SET
			    recipient_staff_id = EXCLUDED.recipient_staff_id,
			    delivery_status = 'pending',
			    attempt_count = 0,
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
			UPDATE conversation_message_deliveries reminder
			SET delivery_status = CASE
			        WHEN COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60) > 0
			         AND EXISTS (
			             SELECT 1
			             FROM conversation_messages message
			             JOIN conversations conversation ON conversation.id = message.conversation_id
			             JOIN conversation_participants participant
			               ON participant.conversation_id = conversation.id
			              AND participant.staff_id = reminder.recipient_staff_id
			              AND participant.left_at IS NULL
			             WHERE message.id = reminder.message_id
			               AND conversation.assigned_curator_staff_id = reminder.recipient_staff_id
			               AND NOT EXISTS (
			                   SELECT 1 FROM conversation_message_reads read_mark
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
			            FROM staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60) > 0
			         AND EXISTS (
			             SELECT 1
			             FROM conversation_messages message
			             JOIN conversations conversation ON conversation.id = message.conversation_id
			             JOIN conversation_participants participant
			               ON participant.conversation_id = conversation.id
			              AND participant.staff_id = reminder.recipient_staff_id
			              AND participant.left_at IS NULL
			             WHERE message.id = reminder.message_id
			               AND conversation.assigned_curator_staff_id = reminder.recipient_staff_id
			               AND NOT EXISTS (
			                   SELECT 1 FROM conversation_message_reads read_mark
			                   WHERE read_mark.message_id = message.id
			                     AND read_mark.conversation_id = conversation.id
			                     AND read_mark.participant_id = participant.id
			               )
			         )
			        THEN now() + make_interval(mins => COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60))
			        ELSE reminder.next_attempt_at
			    END,
			    attempt_count = 0,
			    locked_at = NULL,
			    sent_at = NULL,
			    last_notified_at = now(),
			    last_error_code = CASE
			        WHEN COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM staff_notification_preferences preferences
			            WHERE preferences.staff_id = reminder.recipient_staff_id
			        ), 60) = 0 THEN 'unread_reminder_disabled'
			        ELSE NULL
			    END,
			    last_error_at = CASE
			        WHEN COALESCE((
			            SELECT preferences.unread_message_interval_minutes
			            FROM staff_notification_preferences preferences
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

	return nil
}
