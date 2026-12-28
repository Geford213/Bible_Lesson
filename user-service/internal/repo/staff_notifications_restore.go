package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func restoreStaffNotificationsTx(ctx context.Context, tx pgx.Tx, staffID int64) error {
	// Restore curator notifications and reminders only while the employee remains the active assignee.
	if _, err := tx.Exec(ctx, `
		UPDATE "user".conversation_message_deliveries delivery
		SET delivery_status = 'pending', recipient_staff_id = $1, attempt_count = 0,
		    next_attempt_at = now(), locked_at = NULL, last_error_code = NULL,
		    last_error_at = NULL, updated_at = now()
		WHERE delivery.channel IN ('curator_telegram', 'curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'curator_unread_reminder')
		  AND delivery.recipient_staff_id = $1 AND delivery.delivery_status = 'failed'
		  AND delivery.last_error_code IN ('curator_telegram_not_linked', 'telegram_recipient_unavailable',
		                                  'curator_account_inactive', 'curator_role_inactive',
		                                  'curator_assignment_missing')
		  AND EXISTS (
		    SELECT 1 FROM "user".staff_accounts staff
		    JOIN "user".staff_role_assignments assignment ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
		    JOIN "user".staff_roles role ON role.id = assignment.role_id AND role.role_code IN ('curator', 'administrator')
		    WHERE staff.id = $1 AND staff.account_status = 'active' AND staff.telegram_id IS NOT NULL
		  )
		  AND EXISTS (
		    SELECT 1 FROM "user".conversation_messages message
		    JOIN "user".conversations conversation ON conversation.id = message.conversation_id
		    JOIN "user".student_curator_assignments assignment
		      ON assignment.student_id = conversation.student_id
		     AND assignment.curator_staff_id = $1 AND assignment.status = 'active'
		    WHERE message.id = delivery.message_id
		  )
		  AND (
		    delivery.channel IN ('curator_telegram', 'curator_unread_reminder')
		    OR EXISTS (
		      SELECT 1 FROM "user".conversation_response_waits wait
		      WHERE wait.id = delivery.response_wait_id
		        AND wait.generation = delivery.response_wait_generation
		        AND wait.student_message_id = delivery.message_id AND wait.responded_at IS NULL
		    )
		  )
	`, staffID); err != nil {
		return mapDatabaseError("восстановить уведомления куратора", err)
	}
	// Deterministic administrator policy: the oldest active administrator with a linked Telegram receives escalations.
	if _, err := tx.Exec(ctx, `
		UPDATE "user".conversation_message_deliveries delivery
		SET delivery_status = 'pending', recipient_staff_id = $1, attempt_count = 0,
		    next_attempt_at = now(), locked_at = NULL, last_error_code = NULL,
		    last_error_at = NULL, updated_at = now()
		WHERE delivery.channel = 'admin_escalation' AND delivery.delivery_status = 'failed'
		  AND delivery.last_error_code IN ('admin_telegram_not_linked', 'telegram_recipient_unavailable',
		                                  'curator_account_inactive', 'curator_role_inactive')
		  AND $1 = (
		    SELECT staff.id FROM "user".staff_accounts staff
		    JOIN "user".staff_role_assignments assignment ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
		    JOIN "user".staff_roles role ON role.id = assignment.role_id AND role.role_code = 'administrator'
		    WHERE staff.account_status = 'active' AND staff.telegram_id IS NOT NULL
		    ORDER BY staff.created_at ASC, staff.id ASC LIMIT 1
		  )
		  AND EXISTS (
		    SELECT 1 FROM "user".conversation_response_waits wait
		    WHERE wait.id = delivery.response_wait_id
		      AND wait.generation = delivery.response_wait_generation
		      AND wait.student_message_id = delivery.message_id AND wait.responded_at IS NULL
		  )
	`, staffID); err != nil {
		return mapDatabaseError("восстановить эскалации администратора", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE "user".staff_event_notification_deliveries delivery
		SET delivery_status = 'pending', attempt_count = 0,
		    next_attempt_at = now(), locked_at = NULL, last_error_code = NULL,
		    last_error_at = NULL, updated_at = now()
		WHERE delivery.recipient_staff_id = $1
		  AND delivery.delivery_status = 'failed'
		  AND delivery.last_error_code IN ('staff_telegram_not_linked', 'telegram_recipient_unavailable')
		  AND EXISTS (
		      SELECT 1 FROM "user".staff_accounts staff
		      WHERE staff.id = $1 AND staff.account_status = 'active' AND staff.telegram_id IS NOT NULL
		  )
		  AND (
		      (delivery.event_type = 'student_message_received' AND EXISTS (
		          SELECT 1 FROM "user".staff_role_assignments assignment JOIN "user".staff_roles role ON role.id=assignment.role_id
		          WHERE assignment.staff_id=$1 AND assignment.revoked_at IS NULL AND role.role_code='administrator'
		      ) AND NOT EXISTS (SELECT 1 FROM "user".conversations conversation WHERE conversation.id=delivery.conversation_id AND conversation.assigned_curator_staff_id=$1))
		      OR (delivery.event_type = 'student_lesson_completed' AND (
		          EXISTS (SELECT 1 FROM "user".staff_role_assignments assignment JOIN "user".staff_roles role ON role.id=assignment.role_id WHERE assignment.staff_id=$1 AND assignment.revoked_at IS NULL AND role.role_code='administrator')
		          OR EXISTS (SELECT 1 FROM "user".student_curator_assignments assignment JOIN "user".staff_role_assignments ra ON ra.staff_id=assignment.curator_staff_id AND ra.revoked_at IS NULL JOIN "user".staff_roles role ON role.id=ra.role_id WHERE assignment.student_id=delivery.student_id AND assignment.curator_staff_id=$1 AND assignment.status='active' AND role.role_code='curator')
		      ))
		  )
	`, staffID); err != nil {
		return mapDatabaseError("восстановить уведомления о действиях учеников", err)
	}
	return nil
}

func (r *StaffTelegramRepository) RestoreNotifications(ctx context.Context, staffID int64) error {
	if staffID <= 0 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать восстановление Telegram-уведомлений", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := restoreStaffNotificationsTx(ctx, tx, staffID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать восстановление Telegram-уведомлений", err)
	}
	return nil
}
