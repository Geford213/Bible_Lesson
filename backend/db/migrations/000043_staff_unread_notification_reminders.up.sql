ALTER TABLE public.staff_notification_preferences
    ADD COLUMN unread_message_interval_minutes INTEGER NOT NULL DEFAULT 60,
    ADD CONSTRAINT staff_notification_preferences_unread_interval_chk
        CHECK (unread_message_interval_minutes IN (0, 60, 120, 360, 1440));

ALTER TABLE public.conversation_message_deliveries
    ADD COLUMN last_notified_at TIMESTAMPTZ;

ALTER TABLE public.staff_event_notification_deliveries
    ADD COLUMN last_notified_at TIMESTAMPTZ;

ALTER TABLE public.conversation_message_deliveries
    DROP CONSTRAINT conversation_message_deliveries_channel_check,
    DROP CONSTRAINT conversation_message_deliveries_recipient_check,
    ADD CONSTRAINT conversation_message_deliveries_channel_check CHECK (
        channel IN ('telegram', 'curator_telegram', 'curator_transfer',
                    'curator_reminder_4h', 'curator_reminder_24h',
                    'admin_escalation', 'curator_unread_reminder')
    ),
    ADD CONSTRAINT conversation_message_deliveries_recipient_check CHECK (
        (channel = 'telegram' AND recipient_chat_id IS NOT NULL AND recipient_staff_id IS NULL
            AND response_wait_id IS NULL AND response_wait_generation IS NULL)
        OR
        (channel = 'curator_telegram' AND recipient_chat_id IS NULL
            AND response_wait_id IS NULL AND response_wait_generation IS NULL)
        OR
        (channel = 'curator_unread_reminder' AND recipient_chat_id IS NULL
            AND response_wait_id IS NULL AND response_wait_generation IS NULL)
        OR
        (channel IN ('curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'admin_escalation')
            AND recipient_chat_id IS NULL AND response_wait_id IS NOT NULL
            AND response_wait_generation IS NOT NULL AND response_wait_generation > 0)
    );

CREATE INDEX conversation_message_deliveries_unread_due_idx
    ON public.conversation_message_deliveries (next_attempt_at, id)
    WHERE channel = 'curator_unread_reminder'
      AND delivery_status IN ('pending', 'retry');

-- Backfill repeats for already-delivered student messages that remain unread.
INSERT INTO public.conversation_message_deliveries (
    message_id, channel, recipient_staff_id, delivery_status,
    next_attempt_at, last_notified_at
)
SELECT delivery.message_id,
       'curator_unread_reminder',
       delivery.recipient_staff_id,
       'pending',
       GREATEST(now(), COALESCE(delivery.sent_at, delivery.created_at) + INTERVAL '60 minutes'),
       COALESCE(delivery.sent_at, delivery.created_at)
FROM public.conversation_message_deliveries delivery
JOIN public.conversation_messages message ON message.id = delivery.message_id
JOIN public.conversations conversation ON conversation.id = message.conversation_id
JOIN public.conversation_participants participant
  ON participant.conversation_id = conversation.id
 AND participant.staff_id = delivery.recipient_staff_id
 AND participant.left_at IS NULL
LEFT JOIN public.staff_notification_preferences preferences
  ON preferences.staff_id = delivery.recipient_staff_id
WHERE delivery.channel = 'curator_telegram'
  AND delivery.delivery_status = 'sent'
  AND conversation.assigned_curator_staff_id = delivery.recipient_staff_id
  AND COALESCE(preferences.unread_message_interval_minutes, 60) > 0
  AND NOT EXISTS (
      SELECT 1
      FROM public.conversation_message_reads read_mark
      WHERE read_mark.message_id = message.id
        AND read_mark.conversation_id = conversation.id
        AND read_mark.participant_id = participant.id
  )
ON CONFLICT (message_id, channel) DO NOTHING;
-- Existing administrator message alerts also enter the repeat schedule when the assigned curator has not read them.
UPDATE public.staff_event_notification_deliveries delivery
SET delivery_status = 'pending',
    sent_at = NULL,
    next_attempt_at = GREATEST(
        now(),
        COALESCE(delivery.sent_at, delivery.created_at) + INTERVAL '60 minutes'
    ),
    last_notified_at = COALESCE(delivery.sent_at, delivery.created_at),
    updated_at = now()
FROM public.conversations conversation
JOIN public.conversation_participants participant
  ON participant.conversation_id = conversation.id
 AND participant.staff_id = conversation.assigned_curator_staff_id
 AND participant.left_at IS NULL
WHERE delivery.event_type = 'student_message_received'
  AND delivery.delivery_status = 'sent'
  AND delivery.conversation_id = conversation.id
  AND COALESCE((
      SELECT preferences.unread_message_interval_minutes
      FROM public.staff_notification_preferences preferences
      WHERE preferences.staff_id = delivery.recipient_staff_id
  ), 60) > 0
  AND NOT EXISTS (
      SELECT 1
      FROM public.conversation_message_reads read_mark
      WHERE read_mark.message_id = delivery.message_id
        AND read_mark.conversation_id = delivery.conversation_id
        AND read_mark.participant_id = participant.id
  );
