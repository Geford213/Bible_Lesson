package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffEventNotificationRepository persists and claims notifications for student events.
type StaffEventNotificationRepository struct {
	pool *pgxpool.Pool
}

func NewStaffEventNotificationRepository(pool *pgxpool.Pool) *StaffEventNotificationRepository {
	return &StaffEventNotificationRepository{pool: pool}
}

func (r *StaffEventNotificationRepository) ClaimDueStaffEventNotification(
	ctx context.Context,
	lease time.Duration,
) (domain.StaffEventNotification, error) {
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

func (r *StaffEventNotificationRepository) MarkStaffEventNotificationSent(ctx context.Context, id int64) error {
	return r.update(ctx, id, `
		UPDATE public.staff_event_notification_deliveries
		SET delivery_status = 'sent', sent_at = now(), locked_at = NULL,
		    last_error_code = NULL, last_error_at = NULL, updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing'
	`)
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
		SET delivery_status = 'cancelled', locked_at = NULL, updated_at = now()
		WHERE id = $1 AND delivery_status = 'processing'
	`)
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
