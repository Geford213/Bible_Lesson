package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
)

// StaffEventNotificationRepository persists and claims notifications for student events.
type StaffEventNotificationRepository struct {
	pool DatabaseExecutor
}

func NewStaffEventNotificationRepository(pool DatabaseExecutor) *StaffEventNotificationRepository {
	return &StaffEventNotificationRepository{pool: pool}
}

func (r *StaffEventNotificationRepository) ClaimDueStaffEventNotification(
	ctx context.Context,
	lease time.Duration,
) (domain.StaffEventNotification, error) {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil {
		return domain.StaffEventNotification{}, fmt.Errorf("staff event notification repository is not configured")
	}
	if lease <= 0 {
		lease = 2 * time.Minute
	}

	var delivery domain.StaffEventNotification
	err := r.pool.QueryRow(ctx, `
		WITH candidate AS (
			SELECT id
			FROM "user".staff_event_notification_deliveries
			WHERE (delivery_status IN ('pending', 'retry') AND next_attempt_at <= now())
			   OR (delivery_status = 'processing'
			       AND locked_at <= now() - ($1::bigint * interval '1 microsecond'))
			ORDER BY next_attempt_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		),
		claimed AS (
			UPDATE "user".staff_event_notification_deliveries delivery
			SET delivery_status = 'processing',
			    attempt_count = delivery.attempt_count + 1,
			    locked_at = now(),
			    last_error_code = NULL,
			    last_error_at = NULL,
			    updated_at = now()
			FROM candidate
			WHERE delivery.id = candidate.id
			RETURNING delivery.*
		)
		SELECT delivery.id,
		       delivery.attempt_count,
		       delivery.event_type,
		       delivery.recipient_staff_id,
		       COALESCE(staff.telegram_id, 0)::BIGINT,
		       student.display_name,
		       ''::text,
		       ''::text,
		       COALESCE(delivery.conversation_id, 0)::BIGINT,
		       COALESCE(message.message_type, ''),
		       COALESCE(message.body_text, ''),
		       COALESCE(preferences.notifications_enabled, TRUE),
		       COALESCE(preferences.quiet_hours_enabled, FALSE),
		       COALESCE(preferences.timezone, 'UTC'),
		       to_char(COALESCE(preferences.quiet_start, TIME '22:00'), 'HH24:MI'),
		       to_char(COALESCE(preferences.quiet_end, TIME '08:00'), 'HH24:MI'),
		       COALESCE(preferences.unread_message_interval_minutes, 60),
		       delivery.last_notified_at IS NOT NULL,
		       CASE WHEN delivery.event_type = 'student_message_received' THEN EXISTS (
		           SELECT 1
		           FROM "user".conversations unread_conversation
		           JOIN "user".conversation_participants unread_participant
		             ON unread_participant.conversation_id = unread_conversation.id
		            AND unread_participant.staff_id = unread_conversation.assigned_curator_staff_id
		            AND unread_participant.left_at IS NULL
		           WHERE unread_conversation.id = delivery.conversation_id
		             AND NOT EXISTS (
		                 SELECT 1
		                 FROM "user".conversation_message_reads read_mark
		                 WHERE read_mark.message_id = delivery.message_id
		                   AND read_mark.conversation_id = delivery.conversation_id
		                   AND read_mark.participant_id = unread_participant.id
		             )
		       ) ELSE FALSE END,
		       CASE WHEN staff.account_status <> 'active' THEN FALSE
		         WHEN delivery.event_type = 'student_message_received' THEN (EXISTS (SELECT 1 FROM "user".staff_role_assignments a JOIN "user".staff_roles r ON r.id=a.role_id WHERE a.staff_id=staff.id AND a.revoked_at IS NULL AND r.role_code='administrator') AND NOT EXISTS (SELECT 1 FROM "user".conversations c WHERE c.id=delivery.conversation_id AND c.assigned_curator_staff_id=staff.id))
		         ELSE (EXISTS (SELECT 1 FROM "user".staff_role_assignments a JOIN "user".staff_roles r ON r.id=a.role_id WHERE a.staff_id=staff.id AND a.revoked_at IS NULL AND r.role_code='administrator') OR EXISTS (SELECT 1 FROM "user".student_curator_assignments a JOIN "user".staff_role_assignments ra ON ra.staff_id=a.curator_staff_id AND ra.revoked_at IS NULL JOIN "user".staff_roles r ON r.id=ra.role_id WHERE a.student_id=delivery.student_id AND a.curator_staff_id=staff.id AND a.status='active' AND r.role_code='curator'))
		       END AS current_recipient
		FROM claimed delivery
		JOIN "user".staff_accounts staff ON staff.id = delivery.recipient_staff_id
		JOIN "user".students student ON student.id = delivery.student_id
		LEFT JOIN "user".conversation_messages message ON message.id = delivery.message_id
		LEFT JOIN "user".staff_notification_preferences preferences ON preferences.staff_id = staff.id
	`, lease.Microseconds()).Scan(
		&delivery.ID,
		&delivery.AttemptCount,
		&delivery.EventType,
		&delivery.RecipientStaffID,
		&delivery.RecipientChatID,
		&delivery.StudentDisplayName,
		&delivery.LessonTitle,
		&delivery.CourseTitle,
		&delivery.ConversationID,
		&delivery.MessageType,
		&delivery.MessageText,
		&delivery.NotificationsEnabled,
		&delivery.QuietHoursEnabled,
		&delivery.Timezone,
		&delivery.QuietStart,
		&delivery.QuietEnd,
		&delivery.UnreadReminderIntervalMinutes,
		&delivery.IsUnreadReminder,
		&delivery.UnreadMessage,
		&delivery.Current,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffEventNotification{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StaffEventNotification{}, mapDatabaseError("получить уведомление о событии ученика", err)
	}
	return delivery, nil
}

func (r *StaffEventNotificationRepository) MarkStaffEventNotificationSent(ctx context.Context, id int64, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	if r == nil || r.pool == nil || id <= 0 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать фиксацию уведомления о событии ученика", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var eventType string
	err = tx.QueryRow(ctx, `
		SELECT event_type
		FROM "user".staff_event_notification_deliveries
		WHERE id = $1 AND delivery_status = 'processing' AND ($2 = 0 OR attempt_count = $2)
		FOR UPDATE
	`, id, attempt).Scan(&eventType)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("прочитать завершаемое уведомление о событии ученика", err)
	}

	if eventType == "student_message_received" {
		_, err = tx.Exec(ctx, `
			WITH reminder_state AS (
			    SELECT COALESCE(preferences.unread_message_interval_minutes, 60) AS interval_minutes,
			           EXISTS (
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
			           ) AS unread
			    FROM "user".staff_event_notification_deliveries delivery
			    LEFT JOIN "user".staff_notification_preferences preferences
			      ON preferences.staff_id = delivery.recipient_staff_id
			    WHERE delivery.id = $1
			)
			UPDATE "user".staff_event_notification_deliveries delivery
			SET delivery_status = CASE
			        WHEN reminder_state.unread AND reminder_state.interval_minutes > 0 THEN 'pending'
			        ELSE 'sent'
			    END,
			    sent_at = CASE
			        WHEN reminder_state.unread AND reminder_state.interval_minutes > 0 THEN NULL
			        ELSE now()
			    END,
			    next_attempt_at = CASE
			        WHEN reminder_state.unread AND reminder_state.interval_minutes > 0
			        THEN now() + make_interval(mins => reminder_state.interval_minutes)
			        ELSE delivery.next_attempt_at
			    END,
			    last_notified_at = CASE
			        WHEN reminder_state.unread AND reminder_state.interval_minutes > 0 THEN now()
			        ELSE delivery.last_notified_at
			    END,
			    locked_at = NULL,
			    last_error_code = NULL,
			    last_error_at = NULL,
			    updated_at = now()
			FROM reminder_state
			WHERE delivery.id = $1 AND delivery.delivery_status = 'processing' AND ($2 = 0 OR delivery.attempt_count = $2)
		`, id, attempt)
	} else {
		_, err = tx.Exec(ctx, `
			UPDATE "user".staff_event_notification_deliveries
			SET delivery_status = 'sent', sent_at = now(), locked_at = NULL,
			    last_error_code = NULL, last_error_at = NULL, updated_at = now()
			WHERE id = $1 AND delivery_status = 'processing' AND ($2 = 0 OR attempt_count = $2)
		`, id, attempt)
	}
	if err != nil {
		return mapDatabaseError("запланировать следующий повтор уведомления о сообщении", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать доставку уведомления о событии ученика", err)
	}
	return nil
}

func (r *StaffEventNotificationRepository) DeferStaffEventNotification(ctx context.Context, id int64, until time.Time, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	if attempt <= 0 { return ErrInvalidInput }
	return r.update(ctx, id, `
		UPDATE "user".staff_event_notification_deliveries
		SET delivery_status = 'pending', next_attempt_at = $2, locked_at = NULL, updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing' AND attempt_count = $3
	`, until, attempt)
}

func (r *StaffEventNotificationRepository) ScheduleStaffEventNotificationRetry(ctx context.Context, id int64, code string, delay time.Duration, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	if attempt <= 0 { return ErrInvalidInput }
	if delay <= 0 { delay = time.Second }
	return r.update(ctx, id, `
		UPDATE "user".staff_event_notification_deliveries
		SET delivery_status = 'retry', next_attempt_at = now() + ($3::bigint * interval '1 microsecond'),
		    locked_at = NULL, last_error_code = $2, last_error_at = now(), updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing' AND attempt_count = $4
	`, code, delay.Microseconds(), attempt)
}

func (r *StaffEventNotificationRepository) MarkStaffEventNotificationFailed(ctx context.Context, id int64, code string, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	if attempt <= 0 { return ErrInvalidInput }
	return r.update(ctx, id, `
		UPDATE "user".staff_event_notification_deliveries
		SET delivery_status = 'failed', locked_at = NULL,
		    last_error_code = $2, last_error_at = now(), updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing' AND attempt_count = $3
	`, code, attempt)
}

func (r *StaffEventNotificationRepository) MarkStaffEventNotificationCancelled(ctx context.Context, id int64, expectedAttempt ...int) error {
	ctx = withSystemAccess(ctx)
	attempt := 0
	if len(expectedAttempt) > 0 { attempt = expectedAttempt[0] }
	if attempt <= 0 { return ErrInvalidInput }
	return r.update(ctx, id, `
		UPDATE "user".staff_event_notification_deliveries
		SET delivery_status = 'cancelled', locked_at = NULL,
		    last_error_code = CASE
		        WHEN event_type = 'student_message_received'
		         AND last_notified_at IS NOT NULL
		         AND COALESCE((
		             SELECT preferences.unread_message_interval_minutes
		             FROM "user".staff_notification_preferences preferences
		             WHERE preferences.staff_id = staff_event_notification_deliveries.recipient_staff_id
		         ), 60) = 0 THEN 'unread_reminder_disabled'
		        ELSE NULL
		    END,
		    last_error_at = CASE
		        WHEN event_type = 'student_message_received'
		         AND last_notified_at IS NOT NULL
		         AND COALESCE((
		             SELECT preferences.unread_message_interval_minutes
		             FROM "user".staff_notification_preferences preferences
		             WHERE preferences.staff_id = staff_event_notification_deliveries.recipient_staff_id
		         ), 60) = 0 THEN now()
		        ELSE NULL
		    END,
		    updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing' AND attempt_count = $2
	`, attempt)
}

func (r *StaffEventNotificationRepository) update(ctx context.Context, id int64, query string, args ...any) error {
	if id <= 0 {
		return ErrInvalidInput
	}
	allArgs := append([]any{id}, args...)
	tag, err := r.pool.Exec(ctx, query, allArgs...)
	if err != nil {
		return mapDatabaseError("обновить состояние уведомления о событии ученика", err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return nil
}


// EnqueueStudentLessonCompleted creates durable notification rows for the currently
// assigned active curator and active administrators. The operation reads only
// User-owned students, assignments, staff accounts and roles; the lesson enrollment
// identifier is an opaque event reference owned by Lessons.
func (r *StaffEventNotificationRepository) EnqueueStudentLessonCompleted(ctx context.Context, studentID, enrollmentID int64) error {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil || studentID <= 0 || enrollmentID <= 0 {
		return ErrInvalidInput
	}
	_, err := r.pool.Exec(ctx, `
		WITH recipients AS (
			SELECT assignment.curator_staff_id AS staff_id
			FROM "user".student_curator_assignments assignment
			JOIN "user".staff_accounts staff
			  ON staff.id = assignment.curator_staff_id
			 AND staff.account_status = 'active'
			JOIN "user".staff_role_assignments role_assignment
			  ON role_assignment.staff_id = staff.id
			 AND role_assignment.revoked_at IS NULL
			JOIN "user".staff_roles role
			  ON role.id = role_assignment.role_id
			 AND role.role_code = 'curator'
			WHERE assignment.student_id = $1
			  AND assignment.status = 'active'

			UNION

			SELECT staff.id AS staff_id
			FROM "user".staff_accounts staff
			JOIN "user".staff_role_assignments role_assignment
			  ON role_assignment.staff_id = staff.id
			 AND role_assignment.revoked_at IS NULL
			JOIN "user".staff_roles role
			  ON role.id = role_assignment.role_id
			 AND role.role_code = 'administrator'
			WHERE staff.account_status = 'active'
		)
		INSERT INTO "user".staff_event_notification_deliveries
			(event_type, student_id, lesson_enrollment_id, recipient_staff_id)
		SELECT 'student_lesson_completed', $1, $2, recipients.staff_id
		FROM recipients
		ON CONFLICT DO NOTHING
	`, studentID, enrollmentID)
	if err != nil {
		return mapDatabaseError("enqueue lesson completion staff notifications", err)
	}
	return nil
}
