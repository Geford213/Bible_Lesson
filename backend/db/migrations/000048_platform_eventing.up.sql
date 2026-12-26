-- Universal Platform Eventing persistence.
-- Business transactions append through bible_runtime; trusted event workers use
-- the separate bible_system login for dispatch, leases, Inbox and acknowledgements.

CREATE TABLE public.platform_event_aggregate_sequences (
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    last_sequence BIGINT NOT NULL,
    CONSTRAINT platform_event_aggregate_sequences_pkey
        PRIMARY KEY (aggregate_type, aggregate_id),
    CONSTRAINT platform_event_aggregate_sequences_type_chk
        CHECK (octet_length(btrim(aggregate_type)) BETWEEN 1 AND 128),
    CONSTRAINT platform_event_aggregate_sequences_id_chk
        CHECK (octet_length(btrim(aggregate_id)) BETWEEN 1 AND 256),
    CONSTRAINT platform_event_aggregate_sequences_last_sequence_chk
        CHECK (last_sequence > 0)
);

CREATE TABLE public.platform_event_outbox (
    event_id UUID NOT NULL,
    event_type TEXT NOT NULL,
    event_version INTEGER NOT NULL,
    producer TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    sequence_number BIGINT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    envelope JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT platform_event_outbox_pkey PRIMARY KEY (event_id),
    CONSTRAINT platform_event_outbox_aggregate_sequence_uq
        UNIQUE (aggregate_type, aggregate_id, sequence_number),
    CONSTRAINT platform_event_outbox_event_type_chk
        CHECK (event_type ~ '^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$'),
    CONSTRAINT platform_event_outbox_event_version_chk
        CHECK (event_version > 0),
    CONSTRAINT platform_event_outbox_producer_chk
        CHECK (producer ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    CONSTRAINT platform_event_outbox_aggregate_type_chk
        CHECK (octet_length(btrim(aggregate_type)) BETWEEN 1 AND 128),
    CONSTRAINT platform_event_outbox_aggregate_id_chk
        CHECK (octet_length(btrim(aggregate_id)) BETWEEN 1 AND 256),
    CONSTRAINT platform_event_outbox_sequence_chk
        CHECK (sequence_number > 0),
    CONSTRAINT platform_event_outbox_envelope_chk
        CHECK (
            jsonb_typeof(envelope) = 'object'
            AND envelope ?& ARRAY[
                'event_id', 'event_type', 'event_version', 'producer',
                'aggregate_type', 'aggregate_id', 'sequence_number', 'payload'
            ]
            AND COALESCE(envelope->>'event_id' = event_id::TEXT, FALSE)
            AND COALESCE(envelope->>'event_type' = event_type, FALSE)
            AND COALESCE(envelope->>'event_version' = event_version::TEXT, FALSE)
            AND COALESCE(envelope->>'producer' = producer, FALSE)
            AND COALESCE(envelope->>'aggregate_type' = aggregate_type, FALSE)
            AND COALESCE(envelope->>'aggregate_id' = aggregate_id, FALSE)
            AND COALESCE(envelope->>'sequence_number' = sequence_number::TEXT, FALSE)
            AND jsonb_typeof(envelope->'payload') = 'object'
        )
);

-- Dispatch sorts the event stream; the unique aggregate sequence index above
-- also supports the earlier-event ordering check performed by Claim.
CREATE INDEX platform_event_outbox_dispatch_idx
    ON public.platform_event_outbox (
        occurred_at, aggregate_type, aggregate_id, sequence_number, event_id
    );

CREATE TABLE public.platform_event_outbox_targets (
    event_id UUID NOT NULL,
    consumer_name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT platform_event_outbox_targets_pkey
        PRIMARY KEY (event_id, consumer_name),
    CONSTRAINT platform_event_outbox_targets_event_fk
        FOREIGN KEY (event_id)
        REFERENCES public.platform_event_outbox (event_id)
        ON DELETE CASCADE,
    CONSTRAINT platform_event_outbox_targets_consumer_chk
        CHECK (consumer_name ~ '^[a-z][a-z0-9_.-]{0,63}$')
);

-- Claim correlates earlier outbox targets by consumer before a delivery row
-- necessarily exists, so the consumer-first index is intentional.
CREATE INDEX platform_event_outbox_targets_consumer_event_idx
    ON public.platform_event_outbox_targets (consumer_name, event_id);

CREATE TABLE public.platform_event_deliveries (
    event_id UUID NOT NULL,
    consumer_name TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    attempt_count INTEGER NOT NULL DEFAULT 0,
    available_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    lease_owner TEXT,
    lease_token UUID,
    lease_until TIMESTAMPTZ,
    delivered_at TIMESTAMPTZ,
    last_error JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT platform_event_deliveries_pkey
        PRIMARY KEY (event_id, consumer_name),
    CONSTRAINT platform_event_deliveries_target_fk
        FOREIGN KEY (event_id, consumer_name)
        REFERENCES public.platform_event_outbox_targets (event_id, consumer_name)
        ON DELETE CASCADE,
    CONSTRAINT platform_event_deliveries_status_chk
        CHECK (status IN ('pending', 'leased', 'retry', 'delivered', 'dead_letter')),
    CONSTRAINT platform_event_deliveries_attempt_count_chk
        CHECK (attempt_count >= 0),
    CONSTRAINT platform_event_deliveries_lease_chk
        CHECK (
            (status = 'leased'
                AND lease_owner IS NOT NULL
                AND lease_token IS NOT NULL
                AND lease_until IS NOT NULL)
            OR
            (status <> 'leased'
                AND lease_owner IS NULL
                AND lease_token IS NULL
                AND lease_until IS NULL)
        ),
    CONSTRAINT platform_event_deliveries_lease_owner_chk
        CHECK (
            lease_owner IS NULL
            OR (
                octet_length(lease_owner) BETWEEN 1 AND 128
                AND lease_owner = btrim(lease_owner)
            )
        ),
    CONSTRAINT platform_event_deliveries_delivered_at_chk
        CHECK ((status = 'delivered') = (delivered_at IS NOT NULL)),
    CONSTRAINT platform_event_deliveries_last_error_chk
        CHECK (last_error IS NULL OR jsonb_typeof(last_error) = 'object'),
    CONSTRAINT platform_event_deliveries_consumer_chk
        CHECK (consumer_name ~ '^[a-z][a-z0-9_.-]{0,63}$')
);

CREATE INDEX platform_event_deliveries_pending_idx
    ON public.platform_event_deliveries (consumer_name, available_at, event_id)
    WHERE status IN ('pending', 'retry');

CREATE INDEX platform_event_deliveries_lease_idx
    ON public.platform_event_deliveries (consumer_name, lease_until, event_id)
    WHERE status = 'leased';

CREATE INDEX platform_event_deliveries_dead_letter_idx
    ON public.platform_event_deliveries (consumer_name, updated_at DESC, event_id)
    WHERE status = 'dead_letter';

CREATE TABLE public.platform_event_inbox (
    consumer_name TEXT NOT NULL,
    event_id UUID NOT NULL,
    status TEXT NOT NULL,
    attempt_count INTEGER NOT NULL,
    processed_at TIMESTAMPTZ,
    last_error JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT platform_event_inbox_pkey
        PRIMARY KEY (consumer_name, event_id),
    CONSTRAINT platform_event_inbox_delivery_fk
        FOREIGN KEY (event_id, consumer_name)
        REFERENCES public.platform_event_deliveries (event_id, consumer_name)
        ON DELETE CASCADE,
    CONSTRAINT platform_event_inbox_status_chk
        CHECK (status IN ('processing', 'processed', 'failed')),
    CONSTRAINT platform_event_inbox_attempt_count_chk
        CHECK (attempt_count >= 0),
    CONSTRAINT platform_event_inbox_processed_at_chk
        CHECK ((status = 'processed') = (processed_at IS NOT NULL)),
    CONSTRAINT platform_event_inbox_last_error_chk
        CHECK (last_error IS NULL OR jsonb_typeof(last_error) = 'object'),
    CONSTRAINT platform_event_inbox_consumer_chk
        CHECK (consumer_name ~ '^[a-z][a-z0-9_.-]{0,63}$')
);

CREATE INDEX platform_event_inbox_failed_idx
    ON public.platform_event_inbox (consumer_name, created_at DESC, event_id)
    WHERE status = 'failed';

-- Fail closed: newly created eventing tables are not part of the generic
-- runtime DML grant. Runtime can only allocate an aggregate sequence and append
-- an event plus its immutable target snapshot inside its current transaction.
REVOKE ALL PRIVILEGES ON TABLE
    public.platform_event_aggregate_sequences,
    public.platform_event_outbox,
    public.platform_event_outbox_targets,
    public.platform_event_deliveries,
    public.platform_event_inbox
FROM PUBLIC, bible_runtime, bible_system;

-- ON CONFLICT reads the unique-key columns while resolving/updating the
-- aggregate sequence row. Grant SELECT only on those key columns and the
-- returned sequence; this is not table-level SELECT.
GRANT INSERT (aggregate_type, aggregate_id, last_sequence),
      UPDATE (last_sequence),
      SELECT (aggregate_type, aggregate_id, last_sequence)
    ON TABLE public.platform_event_aggregate_sequences
    TO bible_runtime;

GRANT INSERT (
    event_id, event_type, event_version, producer, aggregate_type,
    aggregate_id, sequence_number, occurred_at, envelope
) ON TABLE public.platform_event_outbox TO bible_runtime;

GRANT INSERT (event_id, consumer_name)
    ON TABLE public.platform_event_outbox_targets TO bible_runtime;

-- Only the trusted worker role can inspect the event stream and operate the
-- per-consumer delivery/inbox state. bible_system intentionally inherits the
-- append grants above through its existing membership in bible_runtime.
GRANT SELECT ON TABLE
    public.platform_event_outbox,
    public.platform_event_outbox_targets
TO bible_system;

GRANT SELECT, INSERT, UPDATE
    ON TABLE public.platform_event_deliveries,
                public.platform_event_inbox
TO bible_system;
