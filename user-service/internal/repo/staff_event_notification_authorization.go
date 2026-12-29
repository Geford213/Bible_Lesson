package repository

import (
	"context"
	"errors"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
)

// AuthorizeStaffEventNotification rechecks the staff role, assignment, Telegram
// binding and current preferences immediately before delivery. The attempt
// counter is a fencing token, so a worker whose lease has expired cannot send.
func (r *StaffEventNotificationRepository) AuthorizeStaffEventNotification(
	ctx context.Context,
	id int64,
	expectedAttempt int,
) (domain.StaffNotificationAuthorization, error) {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil || id <= 0 || expectedAttempt <= 0 {
		return domain.StaffNotificationAuthorization{}, ErrInvalidInput
	}
	var result domain.StaffNotificationAuthorization
	err := r.pool.QueryRow(ctx, `
		SELECT
			CASE
				WHEN staff.account_status <> 'active' OR staff.telegram_id IS NULL THEN FALSE
				WHEN delivery.event_type = 'student_message_received' THEN (
					EXISTS (
						SELECT 1
						FROM "user".staff_role_assignments assignment
						JOIN "user".staff_roles role ON role.id = assignment.role_id
						WHERE assignment.staff_id = staff.id
						  AND assignment.revoked_at IS NULL
						  AND role.role_code = 'administrator'
					)
					AND NOT EXISTS (
						SELECT 1 FROM "user".conversations conversation
						WHERE conversation.id = delivery.conversation_id
						  AND conversation.assigned_curator_staff_id = staff.id
					)
				)
				ELSE (
					EXISTS (
						SELECT 1
						FROM "user".staff_role_assignments assignment
						JOIN "user".staff_roles role ON role.id = assignment.role_id
						WHERE assignment.staff_id = staff.id
						  AND assignment.revoked_at IS NULL
						  AND role.role_code = 'administrator'
					)
					OR EXISTS (
						SELECT 1
						FROM "user".student_curator_assignments assignment
						JOIN "user".staff_role_assignments role_assignment
						  ON role_assignment.staff_id = assignment.curator_staff_id
						 AND role_assignment.revoked_at IS NULL
						JOIN "user".staff_roles role ON role.id = role_assignment.role_id
						WHERE assignment.student_id = delivery.student_id
						  AND assignment.curator_staff_id = staff.id
						  AND assignment.status = 'active'
						  AND role.role_code = 'curator'
					)
				)
			END,
			COALESCE(staff.telegram_id, 0)::BIGINT,
			CASE WHEN delivery.event_type = 'student_message_received' THEN EXISTS (
				SELECT 1
				FROM "user".conversations conversation
				JOIN "user".conversation_participants participant
				  ON participant.conversation_id = conversation.id
				 AND participant.staff_id = conversation.assigned_curator_staff_id
				 AND participant.left_at IS NULL
				WHERE conversation.id = delivery.conversation_id
				  AND NOT EXISTS (
					  SELECT 1
					  FROM "user".conversation_message_reads read_mark
					  WHERE read_mark.message_id = delivery.message_id
					    AND read_mark.conversation_id = delivery.conversation_id
					    AND read_mark.participant_id = participant.id
				  )
			) ELSE FALSE END,
			COALESCE(preferences.unread_message_interval_minutes, 60),
			COALESCE(preferences.notifications_enabled, TRUE),
			COALESCE(preferences.quiet_hours_enabled, FALSE),
			COALESCE(preferences.timezone, 'UTC'),
			to_char(COALESCE(preferences.quiet_start, TIME '22:00'), 'HH24:MI'),
			to_char(COALESCE(preferences.quiet_end, TIME '08:00'), 'HH24:MI')
		FROM "user".staff_event_notification_deliveries delivery
		JOIN "user".staff_accounts staff ON staff.id = delivery.recipient_staff_id
		LEFT JOIN "user".staff_notification_preferences preferences ON preferences.staff_id = staff.id
		WHERE delivery.id = $1
		  AND delivery.delivery_status = 'processing'
		  AND delivery.attempt_count = $2
	`, id, expectedAttempt).Scan(
		&result.Current,
		&result.RecipientChatID,
		&result.UnreadMessage,
		&result.UnreadReminderIntervalMinutes,
		&result.NotificationsEnabled,
		&result.QuietHoursEnabled,
		&result.Timezone,
		&result.QuietStart,
		&result.QuietEnd,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffNotificationAuthorization{Current: false}, nil
	}
	if err != nil {
		return domain.StaffNotificationAuthorization{}, mapDatabaseError("reauthorize staff event notification", err)
	}
	return result, nil
}
