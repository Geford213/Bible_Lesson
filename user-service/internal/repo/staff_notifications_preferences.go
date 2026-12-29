package repository

import (
	"context"
	"errors"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
)

func (r *StaffTelegramRepository) GetNotificationPreferences(ctx context.Context, staffID int64) (domain.StaffNotificationPreferences, error) {
	if staffID <= 0 {
		return domain.StaffNotificationPreferences{}, ErrInvalidInput
	}

	var prefs domain.StaffNotificationPreferences
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(preferences.reminders_enabled, TRUE),
		       COALESCE(preferences.notifications_enabled, TRUE),
		       COALESCE(preferences.timezone, 'UTC'),
		       COALESCE(preferences.quiet_hours_enabled, FALSE),
		       to_char(COALESCE(preferences.quiet_start, TIME '22:00'), 'HH24:MI'),
		       to_char(COALESCE(preferences.quiet_end, TIME '08:00'), 'HH24:MI')
		FROM "user".staff_accounts staff
		LEFT JOIN "user".staff_notification_preferences preferences
		  ON preferences.staff_id = staff.id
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
	`, staffID).Scan(&prefs.RemindersEnabled, &prefs.NotificationsEnabled, &prefs.Timezone,
		&prefs.QuietHoursEnabled, &prefs.QuietStart, &prefs.QuietEnd)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffNotificationPreferences{}, ErrInvalidState
	}
	if err != nil {
		return domain.StaffNotificationPreferences{}, mapDatabaseError("прочитать настройки уведомлений", err)
	}
	return prefs, nil
}

func (r *StaffTelegramRepository) UpdateNotificationPreferences(ctx context.Context, staffID int64, prefs domain.StaffNotificationPreferences) error {
	if staffID <= 0 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать изменение настроек уведомлений", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var allowed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM "user".staff_accounts staff
			JOIN "user".staff_role_assignments assignment ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
			JOIN "user".staff_roles role ON role.id = assignment.role_id
			WHERE staff.id = $1 AND staff.account_status = 'active'
			  AND role.role_code IN ('curator', 'administrator')
		)
	`, staffID).Scan(&allowed); err != nil {
		return mapDatabaseError("проверить право менять настройки уведомлений", err)
	}
	if !allowed {
		return ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".staff_notification_preferences
			(staff_id, reminders_enabled, notifications_enabled, timezone, quiet_hours_enabled, quiet_start, quiet_end, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6::time, $7::time, now())
		ON CONFLICT (staff_id) DO UPDATE SET
			reminders_enabled = EXCLUDED.reminders_enabled,
			notifications_enabled = EXCLUDED.notifications_enabled,
			timezone = EXCLUDED.timezone,
			quiet_hours_enabled = EXCLUDED.quiet_hours_enabled,
			quiet_start = EXCLUDED.quiet_start,
			quiet_end = EXCLUDED.quiet_end,
			updated_at = now()
	`, staffID, prefs.RemindersEnabled, prefs.NotificationsEnabled, prefs.Timezone, prefs.QuietHoursEnabled, prefs.QuietStart, prefs.QuietEnd); err != nil {
		return mapDatabaseError("сохранить настройки уведомлений", err)
	}
	if prefs.NotificationsEnabled {
		// Wake only ordinary curator tasks that were deferred while notifications were paused.
		// Future reminder deadlines remain untouched.
		if _, err := tx.Exec(ctx, `
			UPDATE "user".conversation_message_deliveries delivery
			SET next_attempt_at = now(), updated_at = now()
			WHERE delivery.recipient_staff_id = $1
			  AND delivery.delivery_status = 'pending'
			  AND (
			    delivery.channel IN ('curator_telegram', 'curator_transfer')
			    OR (
			      delivery.channel IN ('curator_reminder_4h', 'curator_reminder_24h')
			      AND EXISTS (
			        SELECT 1 FROM "user".conversation_response_waits wait
			        WHERE wait.id = delivery.response_wait_id
			          AND wait.generation = delivery.response_wait_generation
			          AND wait.responded_at IS NULL
			          AND (
			            (delivery.channel = 'curator_reminder_4h' AND wait.first_reminder_at <= now())
			            OR
			            (delivery.channel = 'curator_reminder_24h' AND wait.second_reminder_at <= now())
			          )
			      )
			    )
			  )
		`, staffID); err != nil {
			return mapDatabaseError("возобновить отложенные уведомления куратора", err)
		}
	}
	if !prefs.RemindersEnabled {
		if _, err := tx.Exec(ctx, `
			UPDATE "user".conversation_message_deliveries
			SET delivery_status = 'cancelled', locked_at = NULL, updated_at = now()
			WHERE channel IN ('curator_reminder_4h', 'curator_reminder_24h')
			  AND recipient_staff_id = $1 AND delivery_status IN ('pending', 'retry', 'processing')
		`, staffID); err != nil {
			return mapDatabaseError("отключить напоминания куратора", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `
			INSERT INTO "user".conversation_message_deliveries
				(message_id, channel, recipient_staff_id, delivery_status, next_attempt_at, response_wait_id, response_wait_generation)
			SELECT wait.student_message_id, task.channel, $1, 'pending', GREATEST(task.due_at, now()), wait.id, wait.generation
			FROM "user".conversation_response_waits wait
			JOIN "user".conversations conversation ON conversation.id = wait.conversation_id
			CROSS JOIN LATERAL (VALUES
				('curator_reminder_4h'::text, wait.first_reminder_at),
				('curator_reminder_24h'::text, wait.second_reminder_at)
			) AS task(channel, due_at)
			WHERE wait.curator_staff_id = $1 AND wait.responded_at IS NULL
			  AND conversation.assigned_curator_staff_id = $1 AND conversation.status = 'active'
			ON CONFLICT (message_id, channel) DO UPDATE SET
				recipient_staff_id = EXCLUDED.recipient_staff_id,
				delivery_status = 'pending', attempt_count = 0,
				next_attempt_at = EXCLUDED.next_attempt_at, locked_at = NULL,
				last_error_code = NULL, last_error_at = NULL, updated_at = now()
			WHERE conversation_message_deliveries.delivery_status = 'cancelled'
		`, staffID); err != nil {
			return mapDatabaseError("восстановить активные напоминания куратора", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать настройки уведомлений", err)
	}
	return nil
}
