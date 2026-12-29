package repository

import (
	"context"
)

func (r *ConversationDeliveryRepository) MarkDeliveryFailed(ctx context.Context, deliveryID int64, errorCode string, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 || errorCode == "" {
		return ErrInvalidInput
	}
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user".conversation_message_deliveries
		SET delivery_status = 'failed', locked_at = NULL,
		    last_error_code = $2, last_error_at = now(), updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing' AND ($3 = 0 OR attempt_count = $3)
	`, deliveryID, errorCode, attempt)
	if err != nil {
		return mapDatabaseError("зафиксировать окончательную ошибку Telegram-доставки", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvalidState
	}
	return nil
}
