package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

func (r *StaffTelegramRepository) GetUnreadMessageReminderInterval(ctx context.Context, staffID int64) (int, error) {
	if staffID <= 0 {
		return 0, ErrInvalidInput
	}
	var minutes int
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(preferences.unread_message_interval_minutes, 60)
		FROM "user".staff_accounts staff
		LEFT JOIN "user".staff_notification_preferences preferences ON preferences.staff_id = staff.id
		WHERE staff.id = $1
		  AND staff.account_status = 'active'
		  AND EXISTS (
		      SELECT 1
		      FROM "user".staff_role_assignments assignment
		      JOIN "user".staff_roles role ON role.id = assignment.role_id
		      WHERE assignment.staff_id = staff.id
		        AND assignment.revoked_at IS NULL
		        AND role.role_code IN ('curator', 'administrator')
		  )
	`, staffID).Scan(&minutes)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidState
	}
	if err != nil {
		return 0, mapDatabaseError("получить интервал повторных уведомлений", err)
	}
	return minutes, nil
}

func (r *StaffTelegramRepository) SetUnreadMessageReminderInterval(ctx context.Context, staffID int64, minutes int) error {
	if staffID <= 0 || (minutes != 0 && minutes != 60 && minutes != 120 && minutes != 360 && minutes != 1440) {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать изменение интервала повторных уведомлений", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var allowed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM "user".staff_accounts staff
		    JOIN "user".staff_role_assignments assignment
		      ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
		    JOIN "user".staff_roles role ON role.id = assignment.role_id
		    WHERE staff.id = $1 AND staff.account_status = 'active'
		      AND role.role_code IN ('curator', 'administrator')
		)
	`, staffID).Scan(&allowed); err != nil {
		return mapDatabaseError("проверить сотрудника для изменения интервала уведомлений", err)
	}
	if !allowed {
		return ErrInvalidState
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".staff_notification_preferences (staff_id, unread_message_interval_minutes)
		VALUES ($1, $2)
		ON CONFLICT (staff_id) DO UPDATE SET
		    unread_message_interval_minutes = EXCLUDED.unread_message_interval_minutes,
		    updated_at = now()
	`, staffID, minutes); err != nil {
		return mapDatabaseError("сохранить интервал повторных уведомлений", err)
	}

	if minutes == 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE "user".conversation_message_deliveries
			SET delivery_status = 'cancelled', attempt_count = 0, locked_at = NULL,
			    last_error_code = 'unread_reminder_disabled', last_error_at = now(),
			    updated_at = now()
			WHERE recipient_staff_id = $1
			  AND channel = 'curator_unread_reminder'
			  AND delivery_status IN ('pending', 'retry')
		`, staffID); err != nil {
			return mapDatabaseError("отключить повторные уведомления", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE "user".staff_event_notification_deliveries
			SET delivery_status = 'cancelled', attempt_count = 0, locked_at = NULL,
			    last_error_code = 'unread_reminder_disabled', last_error_at = now(),
			    updated_at = now()
			WHERE recipient_staff_id = $1
			  AND event_type = 'student_message_received'
			  AND last_notified_at IS NOT NULL
			  AND delivery_status IN ('pending', 'retry')
		`, staffID); err != nil {
			return mapDatabaseError("отключить повторы событий о сообщениях", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `
			UPDATE "user".conversation_message_deliveries
			SET delivery_status = 'pending', attempt_count = 0, locked_at = NULL,
			    next_attempt_at = GREATEST(
			        now(),
			        COALESCE(last_notified_at, created_at) + make_interval(mins => $2)
			    ),
			    last_error_code = NULL, last_error_at = NULL, updated_at = now()
			WHERE recipient_staff_id = $1
			  AND channel = 'curator_unread_reminder'
			  AND (
			      delivery_status IN ('pending', 'retry')
			      OR (delivery_status = 'cancelled' AND last_error_code = 'unread_reminder_disabled')
			  )
		`, staffID, minutes); err != nil {
			return mapDatabaseError("пересчитать расписание повторных уведомлений", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE "user".staff_event_notification_deliveries
			SET delivery_status = 'pending', attempt_count = 0, locked_at = NULL,
			    next_attempt_at = GREATEST(
			        now(),
			        COALESCE(last_notified_at, created_at) + make_interval(mins => $2)
			    ),
			    last_error_code = NULL, last_error_at = NULL, updated_at = now()
			WHERE recipient_staff_id = $1
			  AND event_type = 'student_message_received'
			  AND last_notified_at IS NOT NULL
			  AND (
			      delivery_status IN ('pending', 'retry')
			      OR (delivery_status = 'cancelled' AND last_error_code = 'unread_reminder_disabled')
			  )
		`, staffID, minutes); err != nil {
			return mapDatabaseError("пересчитать повторы событий о сообщениях", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать интервал повторных уведомлений", err)
	}
	return nil
}
