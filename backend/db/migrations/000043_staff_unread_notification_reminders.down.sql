DELETE FROM public.conversation_message_deliveries
WHERE channel = 'curator_unread_reminder';

DROP INDEX IF EXISTS public.conversation_message_deliveries_unread_due_idx;

ALTER TABLE public.conversation_message_deliveries
    DROP CONSTRAINT conversation_message_deliveries_recipient_check,
    DROP CONSTRAINT conversation_message_deliveries_channel_check,
    DROP COLUMN last_notified_at,
    ADD CONSTRAINT conversation_message_deliveries_channel_check CHECK (
        channel IN ('telegram', 'curator_telegram', 'curator_transfer',
                    'curator_reminder_4h', 'curator_reminder_24h', 'admin_escalation')
    ),
    ADD CONSTRAINT conversation_message_deliveries_recipient_check CHECK (
        (channel = 'telegram' AND recipient_chat_id IS NOT NULL AND recipient_staff_id IS NULL
            AND response_wait_id IS NULL AND response_wait_generation IS NULL)
        OR
        (channel = 'curator_telegram' AND recipient_chat_id IS NULL
            AND response_wait_id IS NULL AND response_wait_generation IS NULL)
        OR
        (channel IN ('curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'admin_escalation')
            AND recipient_chat_id IS NULL AND response_wait_id IS NOT NULL
            AND response_wait_generation IS NOT NULL AND response_wait_generation > 0)
    );

UPDATE public.staff_event_notification_deliveries
SET delivery_status = 'sent',
    sent_at = COALESCE(last_notified_at, created_at),
    attempt_count = 0,
    locked_at = NULL,
    updated_at = now()
WHERE event_type = 'student_message_received'
  AND delivery_status = 'pending'
  AND last_notified_at IS NOT NULL;

ALTER TABLE public.staff_event_notification_deliveries
    DROP COLUMN last_notified_at;

ALTER TABLE public.staff_notification_preferences
    DROP CONSTRAINT staff_notification_preferences_unread_interval_chk,
    DROP COLUMN unread_message_interval_minutes;
