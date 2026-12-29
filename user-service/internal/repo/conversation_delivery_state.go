package repository

import (
	"context"
	"time"
)

func (r *ConversationDeliveryRepository) DeferDelivery(ctx context.Context, deliveryID int64, nextAttemptAt time.Time, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 || nextAttemptAt.IsZero() {
		return ErrInvalidInput
	}
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user".conversation_message_deliveries delivery
		SET delivery_status = 'pending',
		    next_attempt_at = CASE
		        WHEN delivery.channel = 'telegram' AND NOT EXISTS (
		            SELECT 1
		            FROM "user".conversation_messages message
		            JOIN "user".conversations conversation ON conversation.id = message.conversation_id
		            JOIN "user".student_chat_modes screen_mode ON screen_mode.student_id = conversation.student_id
		            WHERE message.id = delivery.message_id
		              AND screen_mode.lesson_mode_enabled = TRUE
		        ) THEN now()
		        ELSE $2
		    END,
		    locked_at = NULL, updated_at = now()
		WHERE delivery.id = $1 AND delivery.delivery_status = 'processing' AND ($3 = 0 OR delivery.attempt_count = $3)
	`, deliveryID, nextAttemptAt, attempt)
	if err != nil {
		return mapDatabaseError("перенести Telegram-доставку на разрешённое время", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvalidState
	}
	return nil
}

func (r *ConversationDeliveryRepository) MarkDeliveryCancelled(ctx context.Context, deliveryID int64, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 {
		return ErrInvalidInput
	}
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user".conversation_message_deliveries
		SET delivery_status = 'cancelled', locked_at = NULL,
		    last_error_code = CASE
		        WHEN channel = 'curator_unread_reminder'
		         AND COALESCE((
		             SELECT preferences.unread_message_interval_minutes
		             FROM "user".staff_notification_preferences preferences
		             WHERE preferences.staff_id = conversation_message_deliveries.recipient_staff_id
		         ), 60) = 0
		        THEN 'unread_reminder_disabled'
		        ELSE NULL
		    END,
		    last_error_at = CASE
		        WHEN channel = 'curator_unread_reminder'
		         AND COALESCE((
		             SELECT preferences.unread_message_interval_minutes
		             FROM "user".staff_notification_preferences preferences
		             WHERE preferences.staff_id = conversation_message_deliveries.recipient_staff_id
		         ), 60) = 0
		        THEN now()
		        ELSE NULL
		    END,
		    updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing' AND ($2 = 0 OR attempt_count = $2)
	`, deliveryID, attempt)
	if err != nil {
		return mapDatabaseError("отменить неактуальную Telegram-доставку", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvalidState
	}
	return nil
}
