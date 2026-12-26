package repository

import (
	"context"
	"time"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
)

func (r *ConversationDeliveryRepository) DeferDelivery(ctx context.Context, deliveryID int64, nextAttemptAt time.Time) error {
	if deliveryID <= 0 || nextAttemptAt.IsZero() {
		return ErrInvalidInput
	}
	rowsAffected, err := r.execUpdate(ctx, "перенести Telegram-доставку на разрешённое время", `
		UPDATE conversation_message_deliveries delivery
		SET delivery_status = 'pending', attempt_count = GREATEST(0, attempt_count - 1),
		    next_attempt_at = CASE
		        WHEN delivery.channel = 'telegram' AND NOT EXISTS (
		            SELECT 1
		            FROM conversation_messages message
		            JOIN conversations conversation ON conversation.id = message.conversation_id
		            JOIN student_chat_modes screen_mode ON screen_mode.student_id = conversation.student_id
		            WHERE message.id = delivery.message_id
		              AND screen_mode.lesson_mode_enabled = TRUE
		        ) THEN now()
		        ELSE $2
		    END,
		    locked_at = NULL, updated_at = now()
		WHERE delivery.id = $1 AND delivery.delivery_status = 'processing'
	`, deliveryID, nextAttemptAt)
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrInvalidState
	}
	return nil
}

func (r *ConversationDeliveryRepository) MarkDeliveryCancelled(ctx context.Context, deliveryID int64) error {
	if deliveryID <= 0 {
		return ErrInvalidInput
	}
	_, err := r.execUpdate(ctx, "отменить неактуальную Telegram-доставку", `
		UPDATE conversation_message_deliveries
		SET delivery_status = 'cancelled', locked_at = NULL,
		    last_error_code = CASE
		        WHEN channel = 'curator_unread_reminder'
		         AND COALESCE((
		             SELECT preferences.unread_message_interval_minutes
		             FROM staff_notification_preferences preferences
		             WHERE preferences.staff_id = conversation_message_deliveries.recipient_staff_id
		         ), 60) = 0
		        THEN 'unread_reminder_disabled'
		        ELSE NULL
		    END,
		    last_error_at = CASE
		        WHEN channel = 'curator_unread_reminder'
		         AND COALESCE((
		             SELECT preferences.unread_message_interval_minutes
		             FROM staff_notification_preferences preferences
		             WHERE preferences.staff_id = conversation_message_deliveries.recipient_staff_id
		         ), 60) = 0
		        THEN now()
		        ELSE NULL
		    END,
		    updated_at = now()
		WHERE id = $1 AND delivery_status IN ('pending', 'processing', 'retry')
	`, deliveryID)
	return err
}


// execUpdate applies each outbox state transition through the shared Platform
// runner. A worker must own its short DB transaction; an ambient transaction
// is rejected so the Telegram API call never runs while a DB transaction is
// accidentally held open.
func (r *ConversationDeliveryRepository) execUpdate(
	ctx context.Context,
	operation, query string,
	args ...any,
) (int64, error) {
	if r == nil || r.pool == nil || r.runner == nil {
		return 0, ErrInvalidState
	}
	if err := validateSystemWorkerTransactionContext(ctx); err != nil {
		return 0, err
	}
	var rowsAffected int64
	err := withinPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		tag, err := executor.Exec(transactionCtx, query, args...)
		if err != nil {
			return mapDatabaseError(operation, err)
		}
		rowsAffected = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, err
	}
	return rowsAffected, nil
}
