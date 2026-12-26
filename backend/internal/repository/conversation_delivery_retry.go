package repository

import (
	"context"
	"time"
)

func (r *ConversationDeliveryRepository) ScheduleDeliveryRetry(ctx context.Context, deliveryID int64, errorCode string, delay time.Duration) error {
	if deliveryID <= 0 || errorCode == "" {
		return ErrInvalidInput
	}
	if delay < time.Second {
		delay = time.Second
	}
	if delay > 24*time.Hour {
		delay = 24 * time.Hour
	}
	rowsAffected, err := r.execUpdate(ctx, "запланировать повтор Telegram-доставки", `
		UPDATE conversation_message_deliveries
		SET delivery_status = 'retry',
		    next_attempt_at = now() + ($3::double precision * interval '1 second'),
		    locked_at = NULL, last_error_code = $2, last_error_at = now(), updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing'
	`, deliveryID, errorCode, delay.Seconds())
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrInvalidState
	}
	return nil
}
