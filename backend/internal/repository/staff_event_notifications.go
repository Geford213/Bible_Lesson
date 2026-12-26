package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffEventNotificationRepository persists and claims notifications for student events.
type StaffEventNotificationRepository struct {
	pool   *pgxpool.Pool
	runner *platformpostgres.TransactionRunner
}

func NewStaffEventNotificationRepository(pool *pgxpool.Pool) *StaffEventNotificationRepository {
	return &StaffEventNotificationRepository{
		pool: pool, runner: platformpostgres.NewTransactionRunner(pool),
	}
}

func (r *StaffEventNotificationRepository) ClaimDueStaffEventNotification(
	ctx context.Context,
	lease time.Duration,
) (domain.StaffEventNotification, error) {
	if r == nil || r.pool == nil || r.runner == nil {
		return domain.StaffEventNotification{}, ErrInvalidState
	}
	if err := validateSystemWorkerTransactionContext(ctx); err != nil {
		return domain.StaffEventNotification{}, err
	}
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	var delivery domain.StaffEventNotification
	err := withinPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		delivery = domain.StaffEventNotification{}
		return executor.QueryRow(transactionCtx, `
		WITH candidate AS (
			SELECT id
			FROM public.staff_event_notification_deliveries
			WHERE (delivery_status IN ('pending', 'retry') AND next_attempt_at <= now())
			   OR (delivery_status = 'processing'
			       AND locked_at <= now() - ($1::bigint * interval '1 microsecond'))
			ORDER BY next_attempt_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		),
		claimed AS (
			UPDATE public.staff_event_notification_deliveries delivery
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
		       COALESCE(version.title, ''),
		       COALESCE(course.title, ''),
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
		           FROM public.conversations unread_conversation
		           JOIN public.conversation_participants unread_participant
		             ON unread_participant.conversation_id = unread_conversation.id
		            AND unread_participant.staff_id = unread_conversation.assigned_curator_staff_id
		            AND unread_participant.left_at IS NULL
		           WHERE unread_conversation.id = delivery.conversation_id
		             AND NOT EXISTS (
		                 SELECT 1
		                 FROM public.conversation_message_reads read_mark
		                 WHERE read_mark.message_id = delivery.message_id
		                   AND read_mark.conversation_id = delivery.conversation_id
		                   AND read_mark.participant_id = unread_participant.id
		             )
		       ) ELSE FALSE END,
		       CASE
		         WHEN staff.account_status <> 'active' THEN FALSE
		         WHEN delivery.event_type = 'student_message_received' THEN (
		           EXISTS (
		             SELECT 1
		             FROM staff_role_assignments assignment
		             JOIN staff_roles role ON role.id = assignment.role_id
		             WHERE assignment.staff_id = staff.id
		               AND assignment.revoked_at IS NULL
		               AND role.role_code = 'administrator'
		           )
		           AND NOT EXISTS (
		             SELECT 1 FROM conversations conversation
		             WHERE conversation.id = delivery.conversation_id
		               AND conversation.assigned_curator_staff_id = staff.id
		           )
		         )
		         ELSE (
		           EXISTS (
		             SELECT 1
		             FROM staff_role_assignments assignment
		             JOIN staff_roles role ON role.id = assignment.role_id
		             WHERE assignment.staff_id = staff.id
		               AND assignment.revoked_at IS NULL
		               AND role.role_code = 'administrator'
		           )
		           OR EXISTS (
		             SELECT 1
		             FROM student_curator_assignments assignment
		             JOIN staff_role_assignments role_assignment
		               ON role_assignment.staff_id = assignment.curator_staff_id
		              AND role_assignment.revoked_at IS NULL
		             JOIN staff_roles role ON role.id = role_assignment.role_id
		             WHERE assignment.student_id = delivery.student_id
		               AND assignment.curator_staff_id = staff.id
		               AND assignment.status = 'active'
		               AND role.role_code = 'curator'
		           )
		           OR (
		             NOT EXISTS (
		               SELECT 1
		               FROM student_curator_assignments assignment
		               JOIN staff_accounts assigned_staff ON assigned_staff.id = assignment.curator_staff_id
		               JOIN staff_role_assignments assigned_role
		                 ON assigned_role.staff_id = assigned_staff.id AND assigned_role.revoked_at IS NULL
		               JOIN staff_roles assigned_role_type
		                 ON assigned_role_type.id = assigned_role.role_id AND assigned_role_type.role_code = 'curator'
		               WHERE assignment.student_id = delivery.student_id
		                 AND assignment.status = 'active'
		                 AND assigned_staff.account_status = 'active'
		             )
		             AND EXISTS (
		               SELECT 1
		               FROM lesson_enrollments lesson
		               JOIN course_enrollments run ON run.id = lesson.course_enrollment_id
		               JOIN staff_role_assignments role_assignment
		                 ON role_assignment.staff_id = run.curator_staff_id
		                AND role_assignment.revoked_at IS NULL
		               JOIN staff_roles role ON role.id = role_assignment.role_id
		               WHERE lesson.id = delivery.lesson_enrollment_id
		                 AND run.curator_staff_id = staff.id
		                 AND role.role_code = 'curator'
		             )
		           )
		         )
		       END AS current_recipient
		FROM claimed delivery
		JOIN public.staff_accounts staff ON staff.id = delivery.recipient_staff_id
		JOIN public.students student ON student.id = delivery.student_id
		LEFT JOIN public.lesson_enrollments lesson ON lesson.id = delivery.lesson_enrollment_id
		LEFT JOIN public.lesson_versions version ON version.id = lesson.lesson_version_id
		LEFT JOIN public.course_enrollments run ON run.id = lesson.course_enrollment_id
		LEFT JOIN public.courses course ON course.id = run.course_id
		LEFT JOIN public.conversation_messages message ON message.id = delivery.message_id
		LEFT JOIN public.staff_notification_preferences preferences ON preferences.staff_id = staff.id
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
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffEventNotification{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StaffEventNotification{}, mapDatabaseError("получить уведомление о событии ученика", err)
	}
	return delivery, nil
}

func (r *StaffEventNotificationRepository) MarkStaffEventNotificationSent(ctx context.Context, id int64) error {
	if r == nil || r.pool == nil || r.runner == nil {
		return ErrInvalidState
	}
	if id <= 0 {
		return ErrInvalidInput
	}
	if err := validateSystemWorkerTransactionContext(ctx); err != nil {
		return err
	}
	return withinPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		return r.markStaffEventNotificationSentTx(transactionCtx, executor, id)
	})
}

func (r *StaffEventNotificationRepository) markStaffEventNotificationSentTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	id int64,
) error {
	var err error
	var eventType string
	err = tx.QueryRow(ctx, `
		SELECT event_type
		FROM public.staff_event_notification_deliveries
		WHERE id = $1 AND delivery_status = 'processing'
		FOR UPDATE
	`, id).Scan(&eventType)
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
			               FROM public.conversations conversation
			               JOIN public.conversation_participants participant
			                 ON participant.conversation_id = conversation.id
			                AND participant.staff_id = conversation.assigned_curator_staff_id
			                AND participant.left_at IS NULL
			               WHERE conversation.id = delivery.conversation_id
			                 AND NOT EXISTS (
			                     SELECT 1
			                     FROM public.conversation_message_reads read_mark
			                     WHERE read_mark.message_id = delivery.message_id
			                       AND read_mark.conversation_id = delivery.conversation_id
			                       AND read_mark.participant_id = participant.id
			                 )
			           ) AS unread
			    FROM public.staff_event_notification_deliveries delivery
			    LEFT JOIN public.staff_notification_preferences preferences
			      ON preferences.staff_id = delivery.recipient_staff_id
			    WHERE delivery.id = $1
			)
			UPDATE public.staff_event_notification_deliveries delivery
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
			    attempt_count = 0,
			    last_notified_at = CASE
			        WHEN reminder_state.unread AND reminder_state.interval_minutes > 0 THEN now()
			        ELSE delivery.last_notified_at
			    END,
			    locked_at = NULL,
			    last_error_code = NULL,
			    last_error_at = NULL,
			    updated_at = now()
			FROM reminder_state
			WHERE delivery.id = $1 AND delivery.delivery_status = 'processing'
		`, id)
	} else {
		_, err = tx.Exec(ctx, `
			UPDATE public.staff_event_notification_deliveries
			SET delivery_status = 'sent', sent_at = now(), locked_at = NULL,
			    last_error_code = NULL, last_error_at = NULL, updated_at = now()
			WHERE id = $1 AND delivery_status = 'processing'
		`, id)
	}
	if err != nil {
		return mapDatabaseError("запланировать следующий повтор уведомления о сообщении", err)
	}
	return nil
}

func (r *StaffEventNotificationRepository) DeferStaffEventNotification(ctx context.Context, id int64, until time.Time) error {
	return r.update(ctx, id, `
		UPDATE public.staff_event_notification_deliveries
		SET delivery_status = 'pending', next_attempt_at = $2, locked_at = NULL, updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing'
	`, until)
}

func (r *StaffEventNotificationRepository) ScheduleStaffEventNotificationRetry(ctx context.Context, id int64, code string, delay time.Duration) error {
	if delay <= 0 {
		delay = time.Second
	}
	return r.update(ctx, id, `
		UPDATE public.staff_event_notification_deliveries
		SET delivery_status = 'retry', next_attempt_at = now() + ($3::bigint * interval '1 microsecond'),
		    locked_at = NULL, last_error_code = $2, last_error_at = now(), updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing'
	`, code, delay.Microseconds())
}

func (r *StaffEventNotificationRepository) MarkStaffEventNotificationFailed(ctx context.Context, id int64, code string) error {
	return r.update(ctx, id, `
		UPDATE public.staff_event_notification_deliveries
		SET delivery_status = 'failed', locked_at = NULL,
		    last_error_code = $2, last_error_at = now(), updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing'
	`, code)
}

func (r *StaffEventNotificationRepository) MarkStaffEventNotificationCancelled(ctx context.Context, id int64) error {
	return r.update(ctx, id, `
		UPDATE public.staff_event_notification_deliveries
		SET delivery_status = 'cancelled', locked_at = NULL,
		    last_error_code = CASE
		        WHEN event_type = 'student_message_received'
		         AND last_notified_at IS NOT NULL
		         AND COALESCE((
		             SELECT preferences.unread_message_interval_minutes
		             FROM public.staff_notification_preferences preferences
		             WHERE preferences.staff_id = staff_event_notification_deliveries.recipient_staff_id
		         ), 60) = 0 THEN 'unread_reminder_disabled'
		        ELSE NULL
		    END,
		    last_error_at = CASE
		        WHEN event_type = 'student_message_received'
		         AND last_notified_at IS NOT NULL
		         AND COALESCE((
		             SELECT preferences.unread_message_interval_minutes
		             FROM public.staff_notification_preferences preferences
		             WHERE preferences.staff_id = staff_event_notification_deliveries.recipient_staff_id
		         ), 60) = 0 THEN now()
		        ELSE NULL
		    END,
		    updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing'
	`)
}

func (r *StaffEventNotificationRepository) update(ctx context.Context, id int64, query string, args ...any) error {
	if id <= 0 {
		return ErrInvalidInput
	}
	if r == nil || r.pool == nil || r.runner == nil {
		return ErrInvalidState
	}
	if err := validateSystemWorkerTransactionContext(ctx); err != nil {
		return err
	}

	allArgs := append([]any{id}, args...)
	var rowsAffected int64
	err := withinPlatformTransaction(ctx, r.runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		tag, err := executor.Exec(transactionCtx, query, allArgs...)
		if err != nil {
			return mapDatabaseError("обновить состояние уведомления о событии ученика", err)
		}
		rowsAffected = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return err
	}
	if rowsAffected != 1 {
		return domain.ErrNotFound
	}
	return nil
}
