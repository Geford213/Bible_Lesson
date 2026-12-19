-- A staff-channel delivery must record which staff account actually received it.
-- The recipient can legitimately be NULL while work is waiting for assignment,
-- being retried, or being failed/cancelled because no eligible recipient exists.
-- Telegram replies are student-facing and therefore never have a staff recipient.
LOCK TABLE public.conversation_message_deliveries IN SHARE ROW EXCLUSIVE MODE;

DO $$
DECLARE
    v_invalid_count BIGINT;
    v_examples TEXT;
BEGIN
    SELECT count(*)
    INTO v_invalid_count
    FROM public.conversation_message_deliveries delivery
    WHERE delivery.channel <> 'telegram'
      AND delivery.delivery_status = 'sent'
      AND delivery.recipient_staff_id IS NULL;

    IF v_invalid_count > 0 THEN
        SELECT string_agg(
            format(
                'delivery_id=%s message_id=%s channel=%s',
                sample.id,
                sample.message_id,
                sample.channel
            ),
            '; ' ORDER BY sample.id
        )
        INTO v_examples
        FROM (
            SELECT id, message_id, channel
            FROM public.conversation_message_deliveries
            WHERE channel <> 'telegram'
              AND delivery_status = 'sent'
              AND recipient_staff_id IS NULL
            ORDER BY id
            LIMIT 5
        ) AS sample;

        RAISE EXCEPTION
            'Cannot enforce sent staff delivery recipients: % invalid delivery row(s). Examples: %',
            v_invalid_count,
            coalesce(v_examples, 'unavailable')
            USING
                ERRCODE = '23514',
                HINT = 'Review the listed sent staff notifications and determine the actual recipient staff account before rerunning this migration. Do not assign an arbitrary recipient.';
    END IF;
END;
$$;

ALTER TABLE public.conversation_message_deliveries
    ADD CONSTRAINT conversation_message_deliveries_sent_recipient_staff_check
    CHECK (
        channel = 'telegram'
        OR delivery_status <> 'sent'
        OR recipient_staff_id IS NOT NULL
    );
