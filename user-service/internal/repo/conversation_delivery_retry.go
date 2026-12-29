package repository

import (
	"context"
	"time"
)

func (r *ConversationDeliveryRepository) ScheduleDeliveryRetry(ctx context.Context, deliveryID int64, errorCode string, delay time.Duration, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 || errorCode == "" {
		return ErrInvalidInput
	}
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	if delay < time.Second {
		delay = time.Second
	}
	if delay > 24*time.Hour {
		delay = 24 * time.Hour
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user".conversation_message_deliveries
		SET delivery_status = 'retry',
		    next_attempt_at = now() + ($3::double precision * interval '1 second'),
		    locked_at = NULL, last_error_code = $2, last_error_at = now(), updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing' AND ($4 = 0 OR attempt_count = $4)
	`, deliveryID, errorCode, delay.Seconds(), attempt)
	if err != nil {
		return mapDatabaseError("запланировать повтор Telegram-доставки", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvalidState
	}
	return nil
}
