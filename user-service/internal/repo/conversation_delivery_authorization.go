package repository

import (
	"context"
	"errors"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
)

func (r *ConversationDeliveryRepository) CheckCuratorDelivery(ctx context.Context, deliveryID, staffID, telegramID int64, expectedAttempt ...int) (domain.DeliveryAuthorization, error) {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 || staffID <= 0 || telegramID <= 0 {
		return domain.DeliveryAuthorization{}, ErrInvalidInput
	}
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	var result domain.DeliveryAuthorization
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".conversation_message_deliveries delivery
			JOIN "user".conversation_messages message ON message.id = delivery.message_id
			JOIN "user".conversations conversation ON conversation.id = message.conversation_id
			JOIN "user".student_curator_assignments assignment
			  ON assignment.student_id = conversation.student_id
			 AND assignment.curator_staff_id = $2 AND assignment.status = 'active'
			JOIN "user".staff_accounts staff ON staff.id = $2
			  AND staff.account_status = 'active' AND staff.telegram_id = $3
			JOIN "user".staff_role_assignments role_assignment
			  ON role_assignment.staff_id = staff.id AND role_assignment.revoked_at IS NULL
			JOIN "user".staff_roles role ON role.id = role_assignment.role_id AND role.role_code IN ('curator', 'administrator')
			WHERE delivery.id = $1
			  AND delivery.channel IN ('curator_telegram', 'curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'curator_unread_reminder')
			  AND delivery.delivery_status = 'processing'
			  AND ($4 = 0 OR delivery.attempt_count = $4)
			  AND delivery.recipient_staff_id = $2
			  AND conversation.assigned_curator_staff_id = $2
			  AND (
			    delivery.channel IN ('curator_telegram', 'curator_unread_reminder')
			    OR EXISTS (
			      SELECT 1 FROM "user".conversation_response_waits wait
			      WHERE wait.id = delivery.response_wait_id
			        AND wait.generation = delivery.response_wait_generation
			        AND wait.student_message_id = delivery.message_id
			        AND wait.responded_at IS NULL
			    )
			  )
		),
		COALESCE(preferences.notifications_enabled, TRUE),
		COALESCE(preferences.reminders_enabled, TRUE),
		COALESCE(preferences.quiet_hours_enabled, FALSE),
		COALESCE(preferences.unread_message_interval_minutes, 60),
		EXISTS (
		    SELECT 1
		    FROM "user".conversation_participants participant
		    WHERE participant.conversation_id = conversation.id
		      AND participant.staff_id = $2
		      AND participant.left_at IS NULL
		      AND NOT EXISTS (
		          SELECT 1 FROM "user".conversation_message_reads read_mark
		          WHERE read_mark.message_id = message.id
		            AND read_mark.conversation_id = conversation.id
		            AND read_mark.participant_id = participant.id
		      )
		),
		COALESCE(preferences.timezone, 'UTC'),
		to_char(COALESCE(preferences.quiet_start, TIME '22:00'), 'HH24:MI'),
		to_char(COALESCE(preferences.quiet_end, TIME '08:00'), 'HH24:MI')
		FROM "user".conversation_message_deliveries delivery
		JOIN "user".conversation_messages message ON message.id = delivery.message_id
		JOIN "user".conversations conversation ON conversation.id = message.conversation_id
		LEFT JOIN "user".student_curator_assignments current_assignment
		  ON current_assignment.student_id = conversation.student_id AND current_assignment.status = 'active'
		LEFT JOIN "user".staff_notification_preferences preferences
		  ON preferences.staff_id = current_assignment.curator_staff_id
		WHERE delivery.id = $1
		LIMIT 1
	`, deliveryID, staffID, telegramID, attempt).Scan(
		&result.Current, &result.NotificationsEnabled, &result.RemindersEnabled,
		&result.QuietHoursEnabled, &result.UnreadReminderIntervalMinutes, &result.UnreadMessage,
		&result.Timezone, &result.QuietStart, &result.QuietEnd,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DeliveryAuthorization{}, ErrNotFound
		}
		return domain.DeliveryAuthorization{}, mapDatabaseError("повторно проверить адресата Telegram-уведомления", err)
	}
	return result, nil
}

func (r *ConversationDeliveryRepository) IsCurrentCuratorDelivery(ctx context.Context, deliveryID, staffID, telegramID int64) (bool, error) {
	state, err := r.CheckCuratorDelivery(ctx, deliveryID, staffID, telegramID)
	return state.Current, err
}

func (r *ConversationDeliveryRepository) IsCurrentAdminEscalation(ctx context.Context, deliveryID, staffID, telegramID int64, expectedAttempt ...int) (bool, error) {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 || staffID <= 0 || telegramID <= 0 {
		return false, ErrInvalidInput
	}
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	var current bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".conversation_message_deliveries delivery
			JOIN "user".conversation_messages message ON message.id = delivery.message_id
			JOIN "user".conversation_response_waits wait
			  ON wait.id = delivery.response_wait_id
			 AND wait.generation = delivery.response_wait_generation
			 AND wait.student_message_id = message.id
			 AND wait.responded_at IS NULL
			JOIN "user".staff_accounts staff ON staff.id = $2
			  AND staff.account_status = 'active' AND staff.telegram_id = $3
			JOIN "user".staff_role_assignments assignment
			  ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
			JOIN "user".staff_roles role ON role.id = assignment.role_id AND role.role_code = 'administrator'
			WHERE delivery.id = $1 AND delivery.channel = 'admin_escalation'
			  AND delivery.delivery_status = 'processing'
			  AND ($4 = 0 OR delivery.attempt_count = $4)
			  AND delivery.recipient_staff_id = $2
		)
	`, deliveryID, staffID, telegramID, attempt).Scan(&current)
	if err != nil {
		return false, mapDatabaseError("повторно проверить адресата административной эскалации", err)
	}
	return current, nil
}


// AuthorizeDelivery revalidates the recipient against the current assignment/role and
// the exact outbox attempt. attempt_count is a monotonic fencing token.
func (r *ConversationDeliveryRepository) AuthorizeDelivery(ctx context.Context, deliveryID int64, attempt int) (domain.DeliveryAuthorization, error) {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 || attempt <= 0 {
		return domain.DeliveryAuthorization{}, ErrInvalidInput
	}
	var channel string
	var staffID, telegramID int64
	err := r.pool.QueryRow(ctx, `
		SELECT delivery.channel, COALESCE(delivery.recipient_staff_id, 0), COALESCE(staff.telegram_id, 0)
		FROM "user".conversation_message_deliveries delivery
		LEFT JOIN "user".staff_accounts staff ON staff.id = delivery.recipient_staff_id
		WHERE delivery.id = $1 AND delivery.delivery_status = 'processing'
		  AND delivery.attempt_count = $2
	`, deliveryID, attempt).Scan(&channel, &staffID, &telegramID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DeliveryAuthorization{Current: false}, nil
	}
	if err != nil {
		return domain.DeliveryAuthorization{}, mapDatabaseError("load current conversation delivery lease", err)
	}

	var result domain.DeliveryAuthorization
	switch channel {
	case "curator_telegram", "curator_transfer", "curator_reminder_4h", "curator_reminder_24h", "curator_unread_reminder":
		if staffID <= 0 || telegramID <= 0 {
			return domain.DeliveryAuthorization{Current: false}, nil
		}
		result, err = r.CheckCuratorDelivery(ctx, deliveryID, staffID, telegramID, attempt)
	case "admin_escalation":
		result.Current, err = r.IsCurrentAdminEscalation(ctx, deliveryID, staffID, telegramID, attempt)
	default:
		return domain.DeliveryAuthorization{}, ErrInvalidState
	}
	if err != nil {
		return domain.DeliveryAuthorization{}, err
	}
	if result.Current {
		result.RecipientChatID = telegramID
	}
	return result, nil
}


// AuthorizeStudentDelivery revalidates the student's active account and current
// Telegram destination immediately before a reply is sent.
func (r *ConversationDeliveryRepository) AuthorizeStudentDelivery(ctx context.Context, deliveryID int64, expectedAttempt int) (domain.DeliveryAuthorization, error) {
	ctx = withSystemAccess(ctx)
	if deliveryID <= 0 || expectedAttempt <= 0 {
		return domain.DeliveryAuthorization{}, ErrInvalidInput
	}
	var result domain.DeliveryAuthorization
	err := r.pool.QueryRow(ctx, `
		SELECT
			EXISTS (
				SELECT 1
				FROM "user".conversation_message_deliveries delivery
				JOIN "user".conversation_messages message ON message.id = delivery.message_id
				JOIN "user".conversations conversation ON conversation.id = message.conversation_id
				JOIN "user".students student ON student.id = conversation.student_id
				WHERE delivery.id = $1
				  AND delivery.attempt_count = $2
				  AND delivery.delivery_status = 'processing'
				  AND delivery.channel = 'telegram'
				  AND student.account_status = 'active'
				  AND student.telegram_id > 0
			),
			COALESCE((
				SELECT student.telegram_id
				FROM "user".conversation_message_deliveries delivery
				JOIN "user".conversation_messages message ON message.id = delivery.message_id
				JOIN "user".conversations conversation ON conversation.id = message.conversation_id
				JOIN "user".students student ON student.id = conversation.student_id
				WHERE delivery.id = $1
				  AND delivery.attempt_count = $2
				  AND delivery.delivery_status = 'processing'
				  AND delivery.channel = 'telegram'
				  AND student.account_status = 'active'
				  AND student.telegram_id > 0
			), 0)
	`, deliveryID, expectedAttempt).Scan(&result.Current, &result.RecipientChatID)
	if err != nil {
		return domain.DeliveryAuthorization{}, mapDatabaseError("reauthorize student conversation delivery", err)
	}
	return result, nil
}
