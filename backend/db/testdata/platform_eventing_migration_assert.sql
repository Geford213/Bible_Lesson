-- Structural and privilege assertions for migration 000048.
-- Run as the disposable CI bootstrap role after applying all migrations.
DO $eventing_migration_assert$
DECLARE
    v_table_name TEXT;
    v_columns TEXT[];
    v_missing TEXT;
    v_index_name TEXT;
BEGIN
    FOR v_table_name, v_columns IN
        SELECT expected.table_name, expected.columns
        FROM (VALUES
            ('platform_event_aggregate_sequences',
                ARRAY['aggregate_type', 'aggregate_id', 'last_sequence']),
            ('platform_event_outbox',
                ARRAY['event_id', 'event_type', 'event_version', 'producer',
                      'aggregate_type', 'aggregate_id', 'sequence_number',
                      'occurred_at', 'envelope', 'created_at']),
            ('platform_event_outbox_targets',
                ARRAY['event_id', 'consumer_name', 'created_at']),
            ('platform_event_deliveries',
                ARRAY['event_id', 'consumer_name', 'status', 'attempt_count',
                      'available_at', 'lease_owner', 'lease_token', 'lease_until',
                      'delivered_at', 'last_error', 'created_at', 'updated_at']),
            ('platform_event_inbox',
                ARRAY['consumer_name', 'event_id', 'status', 'attempt_count',
                      'processed_at', 'last_error', 'created_at'])
        ) AS expected(table_name, columns)
    LOOP
        SELECT string_agg(required.column_name, ', ' ORDER BY required.column_name)
        INTO v_missing
        FROM unnest(v_columns) AS required(column_name)
        WHERE NOT EXISTS (
            SELECT 1
            FROM information_schema.columns AS column_info
            WHERE column_info.table_schema = 'public'
              AND column_info.table_name = v_table_name
              AND column_info.column_name = required.column_name
        );

        IF v_missing IS NOT NULL THEN
            RAISE EXCEPTION 'platform event table % is missing columns: %',
                v_table_name, v_missing;
        END IF;

        IF NOT EXISTS (
            SELECT 1
            FROM pg_class AS relation
            JOIN pg_namespace AS namespace ON namespace.oid = relation.relnamespace
            JOIN pg_roles AS owner_role ON owner_role.oid = relation.relowner
            WHERE namespace.nspname = 'public'
              AND relation.relname = v_table_name
              AND relation.relkind = 'r'
              AND owner_role.rolname = 'bible_migrator'
        ) THEN
            RAISE EXCEPTION 'platform event table % must be owned by bible_migrator',
                v_table_name;
        END IF;
    END LOOP;

    FOREACH v_index_name IN ARRAY ARRAY[
        'platform_event_outbox_aggregate_sequence_uq',
        'platform_event_outbox_dispatch_idx',
        'platform_event_outbox_targets_consumer_event_idx',
        'platform_event_deliveries_pending_idx',
        'platform_event_deliveries_lease_idx',
        'platform_event_deliveries_dead_letter_idx',
        'platform_event_inbox_failed_idx'
    ]
    LOOP
        IF to_regclass('public.' || v_index_name) IS NULL THEN
            RAISE EXCEPTION 'required platform event index % is missing', v_index_name;
        END IF;
    END LOOP;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.platform_event_outbox_targets'::regclass
          AND conname = 'platform_event_outbox_targets_event_fk'
          AND contype = 'f'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.platform_event_deliveries'::regclass
          AND conname = 'platform_event_deliveries_target_fk'
          AND contype = 'f'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.platform_event_inbox'::regclass
          AND conname = 'platform_event_inbox_delivery_fk'
          AND contype = 'f'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.platform_event_outbox'::regclass
          AND conname = 'platform_event_outbox_pkey'
          AND contype = 'p'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.platform_event_deliveries'::regclass
          AND conname = 'platform_event_deliveries_pkey'
          AND contype = 'p'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'public.platform_event_inbox'::regclass
          AND conname = 'platform_event_inbox_pkey'
          AND contype = 'p'
    ) THEN
        RAISE EXCEPTION 'platform event primary/foreign-key constraints are incomplete';
    END IF;

    IF NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_aggregate_sequences',
            'last_sequence', 'SELECT')
       OR NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_aggregate_sequences',
            'aggregate_type', 'SELECT')
       OR NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_aggregate_sequences',
            'aggregate_id', 'SELECT')
       OR NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_aggregate_sequences',
            'last_sequence', 'UPDATE')
       OR NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_aggregate_sequences',
            'aggregate_type', 'INSERT')
       OR NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_aggregate_sequences',
            'aggregate_id', 'INSERT')
       OR NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_aggregate_sequences',
            'last_sequence', 'INSERT')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_aggregate_sequences', 'SELECT') THEN
        RAISE EXCEPTION 'bible_runtime aggregate-sequence privileges are not least-privilege';
    END IF;

    IF NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_outbox', 'event_id', 'INSERT')
       OR NOT has_column_privilege(
            'bible_runtime', 'public.platform_event_outbox_targets', 'consumer_name', 'INSERT')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_outbox', 'SELECT')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_outbox_targets', 'SELECT')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_deliveries', 'SELECT')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_deliveries', 'INSERT')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_deliveries', 'UPDATE')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_inbox', 'SELECT')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_inbox', 'INSERT')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_inbox', 'UPDATE') THEN
        RAISE EXCEPTION 'bible_runtime has missing append grants or excess service-table privileges';
    END IF;

    IF NOT has_table_privilege(
            'bible_system', 'public.platform_event_outbox', 'SELECT')
       OR NOT has_table_privilege(
            'bible_system', 'public.platform_event_outbox_targets', 'SELECT')
       OR NOT has_table_privilege(
            'bible_system', 'public.platform_event_deliveries', 'SELECT')
       OR NOT has_table_privilege(
            'bible_system', 'public.platform_event_deliveries', 'INSERT')
       OR NOT has_table_privilege(
            'bible_system', 'public.platform_event_deliveries', 'UPDATE')
       OR NOT has_table_privilege(
            'bible_system', 'public.platform_event_inbox', 'SELECT')
       OR NOT has_table_privilege(
            'bible_system', 'public.platform_event_inbox', 'INSERT')
       OR NOT has_table_privilege(
            'bible_system', 'public.platform_event_inbox', 'UPDATE') THEN
        RAISE EXCEPTION 'bible_system is missing required event worker privileges';
    END IF;

    IF has_table_privilege(
            'bible_runtime', 'public.platform_event_deliveries', 'DELETE')
       OR has_table_privilege(
            'bible_system', 'public.platform_event_deliveries', 'DELETE')
       OR has_table_privilege(
            'bible_runtime', 'public.platform_event_inbox', 'DELETE')
       OR has_table_privilege(
            'bible_system', 'public.platform_event_inbox', 'DELETE') THEN
        RAISE EXCEPTION 'eventing roles must not have DELETE privileges';
    END IF;

    IF has_table_privilege('bible_runtime', 'public.schema_migrations', 'SELECT')
       OR has_table_privilege('bible_system', 'public.schema_migrations', 'SELECT') THEN
        RAISE EXCEPTION 'eventing roles must not read public.schema_migrations';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM public.schema_migrations
        WHERE version <> 48 OR dirty
    ) OR NOT EXISTS (
        SELECT 1 FROM public.schema_migrations WHERE version = 48 AND NOT dirty
    ) THEN
        RAISE EXCEPTION 'schema_migrations must contain clean version 48';
    END IF;
END;
$eventing_migration_assert$;
