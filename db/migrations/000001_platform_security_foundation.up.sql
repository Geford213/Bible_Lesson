-- 000001: shared PostgreSQL security foundation (C2).
-- This migration is intentionally limited to shared schemas, technical roles,
-- signed-context verification primitives and the Platform audit ledger.

DO $roles$
DECLARE
    role_name text;
    role_names text[] := ARRAY[
        'auth_owner',
        'user_owner',
        'lessons_owner',
        'platform_owner',
        'platform_context_verifier',
        'platform_audit_writer'
    ];
    role_login boolean;
    role_super boolean;
    role_bypass boolean;
BEGIN
    FOREACH role_name IN ARRAY role_names LOOP
        IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = role_name) THEN
            EXECUTE pg_catalog.format(
                'CREATE ROLE %I NOLOGIN NOSUPERUSER NOBYPASSRLS',
                role_name
            );
        END IF;

        SELECT rolcanlogin, rolsuper, rolbypassrls
          INTO role_login, role_super, role_bypass
          FROM pg_catalog.pg_roles
         WHERE rolname = role_name;

        IF role_login OR role_super OR role_bypass THEN
            RAISE EXCEPTION 'C2 technical role % has unsafe role attributes', role_name;
        END IF;
    END LOOP;
END
$roles$;

GRANT auth_owner, user_owner, lessons_owner, platform_owner,
      platform_context_verifier, platform_audit_writer
TO tele_arch_migrator
WITH INHERIT FALSE, SET TRUE;

GRANT CREATE ON DATABASE tele_arch TO auth_owner, user_owner, lessons_owner, platform_owner;
CREATE SCHEMA auth;
ALTER SCHEMA auth OWNER TO auth_owner;
CREATE SCHEMA "user";
ALTER SCHEMA "user" OWNER TO user_owner;
CREATE SCHEMA lessons;
ALTER SCHEMA lessons OWNER TO lessons_owner;
CREATE SCHEMA platform;
ALTER SCHEMA platform OWNER TO platform_owner;
REVOKE CREATE ON DATABASE tele_arch FROM auth_owner, user_owner, lessons_owner, platform_owner;

-- Each NOLOGIN owner can own objects only in its own schema. The migration
-- identity has temporary DDL capability via explicit schema grants; runtime
-- identities receive USAGE only on their own service schema.
GRANT USAGE, CREATE ON SCHEMA auth TO tele_arch_migrator, auth_owner;
GRANT USAGE, CREATE ON SCHEMA "user" TO tele_arch_migrator, user_owner;
GRANT USAGE, CREATE ON SCHEMA lessons TO tele_arch_migrator, lessons_owner;
GRANT USAGE, CREATE ON SCHEMA platform TO tele_arch_migrator, platform_owner,
    platform_context_verifier, platform_audit_writer;
GRANT USAGE ON SCHEMA auth TO auth_runtime;
GRANT USAGE ON SCHEMA "user" TO user_runtime, user_system;
GRANT USAGE ON SCHEMA lessons TO lessons_runtime, lessons_system;

DO $extension$
DECLARE
    extension_schema text;
BEGIN
    SELECT n.nspname
      INTO extension_schema
      FROM pg_catalog.pg_extension e
      JOIN pg_catalog.pg_namespace n ON n.oid = e.extnamespace
     WHERE e.extname = 'pgcrypto';

    IF extension_schema IS NULL THEN
        EXECUTE 'CREATE EXTENSION pgcrypto WITH SCHEMA platform';
    ELSIF extension_schema <> 'platform' THEN
        RAISE EXCEPTION 'pgcrypto is installed in schema %, expected platform', extension_schema;
    END IF;
END
$extension$;

CREATE TABLE platform.security_context_keys (
    key_id text PRIMARY KEY,
    key_material bytea NOT NULL,
    valid_from timestamptz NOT NULL DEFAULT clock_timestamp(),
    valid_until timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT security_context_keys_id_format
        CHECK (key_id ~ '^[A-Za-z0-9._-]{1,64}

CREATE FUNCTION platform.secure_bytea_equal(left_value bytea, right_value bytea)
RETURNS boolean
LANGUAGE plpgsql
IMMUTABLE
STRICT
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    offset_value integer;
    difference integer := 0;
    value_length integer;
BEGIN
    value_length := pg_catalog.octet_length(left_value);
    IF value_length <> pg_catalog.octet_length(right_value) THEN
        RETURN false;
    END IF;

    IF value_length = 0 THEN
        RETURN true;
    END IF;

    FOR offset_value IN 0..value_length - 1 LOOP
        difference := difference |
            (pg_catalog.get_byte(left_value, offset_value) #
             pg_catalog.get_byte(right_value, offset_value));
    END LOOP;

    RETURN difference = 0;
END
$function$;
CREATE FUNCTION platform.verify_rls_context(
    context_token text,
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    token_parts text[];
    payload_bytes bytea;
    signature_bytes bytea;
    payload_text text;
    fields text[];
    context_key platform.security_context_keys%ROWTYPE;
    expected_signature bytea;
    issued_epoch bigint;
    expires_epoch bigint;
    current_epoch bigint;
    token_txid bigint;
    token_backend integer;
    authorization_revision bigint;
    operation_exists boolean;
    session_identity text := session_user;
BEGIN
    IF context_token IS NULL OR pg_catalog.length(context_token) > 8192 THEN
        RAISE EXCEPTION 'invalid RLS context token' USING ERRCODE = '28000';
    END IF;

    token_parts := pg_catalog.string_to_array(context_token, '.');
    IF pg_catalog.cardinality(token_parts) <> 2
       OR token_parts[1] = ''
       OR token_parts[2] = '' THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END IF;

    BEGIN
        payload_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[1], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[1]) % 4) % 4),
            'base64'
        );
        signature_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[2], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[2]) % 4) % 4),
            'base64'
        );
        payload_text := pg_catalog.convert_from(payload_bytes, 'UTF8');
        fields := pg_catalog.string_to_array(payload_text, '|');
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END;

    IF pg_catalog.cardinality(fields) <> 19
       OR fields[1] <> 'v1'
       OR fields[2] IS NULL
       OR fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[4] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[5] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[6] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[7] !~ '^[a-z][a-z0-9_]{0,62}$'
       OR fields[8] !~ '^[a-z][a-z0-9_]{0,31}$'
       OR fields[9] NOT IN ('student', 'actor', 'service', 'system_operation')
       OR fields[10] IS NULL
       OR fields[11] IS NULL
       OR fields[12] IS NULL
       OR fields[13] IS NULL
       OR fields[14] IS NULL
       OR fields[17] !~ '^[A-Za-z0-9_-]{16,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context claims' USING ERRCODE = '28000';
    END IF;

    IF fields[2] !~ '^[A-Za-z0-9._-]{1,64}$'
       OR fields[10] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[11] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[13] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[14] !~ '^[A-Za-z0-9._:-]{0,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context identity claim' USING ERRCODE = '28000';
    END IF;

    IF fields[5] <> expected_audience
       OR fields[6] <> expected_schema
       OR fields[7] <> expected_resource
       OR fields[8] <> expected_action
       OR fields[9] <> expected_context_type THEN
        RAISE EXCEPTION 'RLS context scope mismatch' USING ERRCODE = '28000';
    END IF;

    IF (session_identity = 'auth_runtime' AND fields[4] <> 'auth-service')
       OR (session_identity = 'user_runtime' AND fields[4] <> 'user-service')
       OR (session_identity = 'lessons_runtime' AND fields[4] <> 'lessons-service')
       OR (session_identity = 'user_system' AND fields[4] <> 'user-system')
       OR (session_identity = 'lessons_system' AND fields[4] <> 'lessons-system')
       OR session_identity NOT IN (
           'auth_runtime', 'user_runtime', 'lessons_runtime',
           'user_system', 'lessons_system'
       ) THEN
        RAISE EXCEPTION 'RLS context caller does not match database identity' USING ERRCODE = '28000';
    END IF;

    IF (fields[9] = 'student' AND (fields[3] <> 'user' OR fields[10] = ''))
       OR (fields[9] = 'actor' AND
           (fields[3] <> 'auth' OR fields[11] = '' OR fields[12] !~ '^[1-9][0-9]*$'))
       OR (fields[9] = 'system_operation' AND
           (fields[3] <> 'platform' OR fields[10] = ''))
       OR (fields[9] = 'service' AND fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')) THEN
        RAISE EXCEPTION 'RLS context issuer/type mismatch' USING ERRCODE = '28000';
    END IF;

    IF fields[12] <> '' AND fields[12] !~ '^[0-9]+$' THEN
        RAISE EXCEPTION 'invalid RLS authorization revision' USING ERRCODE = '28000';
    END IF;
    authorization_revision := CASE WHEN fields[12] = '' THEN 0 ELSE fields[12]::bigint END;

    BEGIN
        token_txid := fields[15]::bigint;
        token_backend := fields[16]::integer;
        issued_epoch := fields[18]::bigint;
        expires_epoch := fields[19]::bigint;
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context numeric claim' USING ERRCODE = '28000';
    END;

    IF token_txid <= 0
       OR token_backend <= 0
       OR token_txid <> pg_catalog.txid_current()
       OR token_backend <> pg_catalog.pg_backend_pid() THEN
        RAISE EXCEPTION 'RLS context transaction binding mismatch' USING ERRCODE = '28000';
    END IF;

    current_epoch := pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.clock_timestamp()))::bigint;
    IF issued_epoch <= 0
       OR expires_epoch <= issued_epoch
       OR expires_epoch - issued_epoch > 300
       OR issued_epoch > current_epoch + 30
       OR expires_epoch <= current_epoch THEN
        RAISE EXCEPTION 'RLS context is outside its validity window' USING ERRCODE = '28000';
    END IF;

    SELECT *
      INTO context_key
      FROM platform.security_context_keys
     WHERE key_id = fields[2]
       AND revoked_at IS NULL
       AND valid_from <= pg_catalog.clock_timestamp()
       AND (valid_until IS NULL OR valid_until > pg_catalog.clock_timestamp());

    IF NOT FOUND THEN
        RAISE EXCEPTION 'RLS context signing key is not active' USING ERRCODE = '28000';
    END IF;

    expected_signature := platform.hmac(payload_bytes, context_key.key_material, 'sha256');
    IF pg_catalog.octet_length(signature_bytes) <> 32
       OR NOT platform.secure_bytea_equal(expected_signature, signature_bytes) THEN
        RAISE EXCEPTION 'RLS context signature is invalid' USING ERRCODE = '28000';
    END IF;

    IF fields[9] = 'system_operation' THEN
        SELECT EXISTS (
            SELECT 1
              FROM platform.security_context_system_operations operation
             WHERE operation.operation_code = fields[10]
               AND operation.caller = fields[4]
               AND operation.audience = fields[5]
               AND operation.schema_name = fields[6]
               AND operation.resource = fields[7]
               AND operation.action = fields[8]
               AND operation.valid_from <= pg_catalog.clock_timestamp()
               AND (operation.valid_until IS NULL OR operation.valid_until > pg_catalog.clock_timestamp())
        ) INTO operation_exists;
        IF NOT operation_exists THEN
            RAISE EXCEPTION 'RLS system operation is not registered' USING ERRCODE = '28000';
        END IF;
    END IF;

    RETURN pg_catalog.jsonb_build_object(
        'format_version', fields[1],
        'key_id', fields[2],
        'issuer', fields[3],
        'caller', fields[4],
        'audience', fields[5],
        'schema', fields[6],
        'resource', fields[7],
        'action', fields[8],
        'context_type', fields[9],
        'subject_id', fields[10],
        'actor_staff_id', fields[11],
        'authorization_revision', authorization_revision,
        'request_id', fields[13],
        'correlation_id', fields[14],
        'transaction_id', token_txid,
        'backend_pid', token_backend,
        'nonce', fields[17],
        'issued_at', pg_catalog.to_timestamp(issued_epoch),
        'expires_at', pg_catalog.to_timestamp(expires_epoch)
    );
END
$function$;
CREATE FUNCTION platform.current_rls_context(
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    context_token text;
BEGIN
    context_token := pg_catalog.current_setting('app.rls_context', true);
    IF context_token IS NULL OR context_token = '' THEN
        RAISE EXCEPTION 'signed RLS context is required' USING ERRCODE = '28000';
    END IF;

    RETURN platform.verify_rls_context(
        context_token,
        expected_audience,
        expected_schema,
        expected_resource,
        expected_action,
        expected_context_type
    );
END
$function$;
CREATE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    previous_valid_until timestamptz DEFAULT NULL
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    existing_key bytea;
    existing_revoked timestamptz;
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may provision keys' USING ERRCODE = '42501';
    END IF;
    IF requested_key_id IS NULL
       OR requested_key_id !~ '^[A-Za-z0-9._-]{1,64}$'
       OR requested_key_material IS NULL
       OR pg_catalog.octet_length(requested_key_material) <> 32 THEN
        RAISE EXCEPTION 'invalid Platform context key material';
    END IF;
    IF previous_valid_until IS NOT NULL
       AND (previous_valid_until <= pg_catalog.clock_timestamp()
            OR previous_valid_until > pg_catalog.clock_timestamp() + interval '15 minutes') THEN
        RAISE EXCEPTION 'previous key overlap must be within fifteen minutes';
    END IF;

    SELECT key_material, revoked_at
      INTO existing_key, existing_revoked
      FROM platform.security_context_keys
     WHERE key_id = requested_key_id;
    IF FOUND THEN
        IF existing_revoked IS NOT NULL
           OR NOT platform.secure_bytea_equal(existing_key, requested_key_material) THEN
            RAISE EXCEPTION 'Platform context key ID is already bound to different material';
        END IF;
        RETURN false;
    END IF;

    IF previous_valid_until IS NULL THEN
        UPDATE platform.security_context_keys
           SET valid_until = pg_catalog.clock_timestamp()
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    ELSE
        UPDATE platform.security_context_keys
           SET valid_until = previous_valid_until
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    END IF;

    INSERT INTO platform.security_context_keys(key_id, key_material)
    VALUES (requested_key_id, requested_key_material);
    RETURN true;
END
$function$;
CREATE FUNCTION platform.revoke_security_context_key(requested_key_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may revoke keys' USING ERRCODE = '42501';
    END IF;
    UPDATE platform.security_context_keys
       SET revoked_at = pg_catalog.clock_timestamp(),
           valid_until = pg_catalog.clock_timestamp()
     WHERE key_id = requested_key_id
       AND revoked_at IS NULL;
    RETURN FOUND;
END
$function$;
CREATE TABLE platform.audit_events (
    source_service text NOT NULL,
    event_id uuid NOT NULL,
    schema_version integer NOT NULL,
    actor_type text NOT NULL,
    actor_id text,
    request_id text,
    correlation_id text,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (source_service, event_id),
    CONSTRAINT platform_audit_source CHECK (source_service IN ('auth', 'user', 'lessons', 'platform')),
    CONSTRAINT platform_audit_schema_version CHECK (schema_version > 0),
    CONSTRAINT platform_audit_actor_type CHECK (actor_type IN ('staff', 'student', 'service', 'system')),
    CONSTRAINT platform_audit_action_length CHECK (pg_catalog.length(action) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_entity_type_length CHECK (pg_catalog.length(entity_type) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_details_size CHECK (pg_catalog.pg_column_size(details) <= 16384)
);
CREATE INDEX platform_audit_actor_time_idx
    ON platform.audit_events (actor_type, actor_id, recorded_at DESC);
CREATE INDEX platform_audit_entity_time_idx
    ON platform.audit_events (entity_type, entity_id, recorded_at DESC);
CREATE INDEX platform_audit_action_time_idx
    ON platform.audit_events (action, recorded_at DESC);

CREATE FUNCTION platform.reject_audit_mutation()
RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    RAISE EXCEPTION 'Platform audit ledger is append-only' USING ERRCODE = '55000';
END
$function$;
CREATE TRIGGER platform_audit_no_update_delete
    BEFORE UPDATE OR DELETE ON platform.audit_events
    FOR EACH ROW EXECUTE FUNCTION platform.reject_audit_mutation();
CREATE TRIGGER platform_audit_no_truncate
    BEFORE TRUNCATE ON platform.audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION platform.reject_audit_mutation();

CREATE FUNCTION platform.append_audit_event(
    requested_event_id uuid,
    requested_source_service text,
    requested_schema_version integer,
    requested_actor_type text,
    requested_actor_id text,
    requested_request_id text,
    requested_correlation_id text,
    requested_action text,
    requested_entity_type text,
    requested_entity_id text,
    requested_details jsonb
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_audit_ingestor' THEN
        RAISE EXCEPTION 'only the Platform audit ingestor may append events' USING ERRCODE = '42501';
    END IF;
    IF requested_event_id IS NULL
       OR requested_source_service NOT IN ('auth', 'user', 'lessons', 'platform')
       OR requested_schema_version IS NULL OR requested_schema_version <= 0
       OR requested_actor_type NOT IN ('staff', 'student', 'service', 'system')
       OR requested_action IS NULL OR pg_catalog.length(requested_action) NOT BETWEEN 1 AND 128
       OR requested_entity_type IS NULL OR pg_catalog.length(requested_entity_type) NOT BETWEEN 1 AND 128
       OR requested_details IS NULL
       OR pg_catalog.pg_column_size(requested_details) > 16384 THEN
        RAISE EXCEPTION 'invalid Platform audit event';
    END IF;

    INSERT INTO platform.audit_events(
        source_service, event_id, schema_version, actor_type, actor_id,
        request_id, correlation_id, action, entity_type, entity_id, details
    )
    VALUES (
        requested_source_service, requested_event_id, requested_schema_version,
        requested_actor_type, requested_actor_id, requested_request_id,
        requested_correlation_id, requested_action, requested_entity_type,
        requested_entity_id, requested_details
    )
    ON CONFLICT (source_service, event_id) DO NOTHING;

    RETURN FOUND;
END
$function$;
-- Revoke PostgreSQL's default PUBLIC EXECUTE before granting the narrow
-- service entry points. Tables have no PUBLIC privileges by default.
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA platform FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA platform FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA platform FROM auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;

GRANT USAGE ON SCHEMA platform TO auth_runtime, user_runtime, user_system,
    lessons_runtime, lessons_system, platform_key_provisioner, platform_audit_ingestor;
GRANT EXECUTE ON FUNCTION platform.hmac(bytea, bytea, text)
    TO platform_context_verifier;
GRANT EXECUTE ON FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.current_rls_context(text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.revoke_security_context_key(text)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    TO platform_audit_ingestor;

-- Transfer object ownership only after all DDL, triggers, indexes and grants
-- have been installed by the migration role.
ALTER TABLE platform.security_context_keys OWNER TO platform_context_verifier;
ALTER TABLE platform.security_context_system_operations OWNER TO platform_context_verifier;
ALTER TABLE platform.audit_events OWNER TO platform_audit_writer;
ALTER FUNCTION platform.secure_bytea_equal(bytea, bytea) OWNER TO platform_context_verifier;
ALTER FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    OWNER TO platform_context_verifier;
ALTER FUNCTION platform.current_rls_context(text, text, text, text, text)
    OWNER TO platform_owner;
ALTER FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    OWNER TO platform_context_verifier;
ALTER FUNCTION platform.revoke_security_context_key(text)
    OWNER TO platform_context_verifier;
ALTER FUNCTION platform.reject_audit_mutation() OWNER TO platform_audit_writer;
ALTER FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    OWNER TO platform_audit_writer;

REVOKE ALL ON platform.security_context_keys FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.security_context_system_operations FROM PUBLIC, auth_runtime,
    user_runtime, user_system, lessons_runtime, lessons_system,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.audit_events FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
),
    CONSTRAINT security_context_keys_material_size
        CHECK (pg_catalog.octet_length(key_material) = 32),
    CONSTRAINT security_context_keys_validity
        CHECK (valid_until IS NULL OR valid_until > valid_from)
);

CREATE TABLE platform.security_context_system_operations (
    operation_code text PRIMARY KEY,
    caller text NOT NULL,
    audience text NOT NULL,
    schema_name text NOT NULL,
    resource text NOT NULL,
    action text NOT NULL,
    valid_from timestamptz NOT NULL DEFAULT clock_timestamp(),
    valid_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT security_context_system_operations_code_format
        CHECK (operation_code ~ '^[a-z][a-z0-9_.-]{1,127}

CREATE FUNCTION platform.secure_bytea_equal(left_value bytea, right_value bytea)
RETURNS boolean
LANGUAGE plpgsql
IMMUTABLE
STRICT
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    offset_value integer;
    difference integer := 0;
    value_length integer;
BEGIN
    value_length := pg_catalog.octet_length(left_value);
    IF value_length <> pg_catalog.octet_length(right_value) THEN
        RETURN false;
    END IF;

    IF value_length = 0 THEN
        RETURN true;
    END IF;

    FOR offset_value IN 0..value_length - 1 LOOP
        difference := difference |
            (pg_catalog.get_byte(left_value, offset_value) #
             pg_catalog.get_byte(right_value, offset_value));
    END LOOP;

    RETURN difference = 0;
END
$function$;
ALTER FUNCTION platform.secure_bytea_equal(bytea, bytea) OWNER TO platform_context_verifier;

CREATE FUNCTION platform.verify_rls_context(
    context_token text,
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    token_parts text[];
    payload_bytes bytea;
    signature_bytes bytea;
    payload_text text;
    fields text[];
    context_key platform.security_context_keys%ROWTYPE;
    expected_signature bytea;
    issued_epoch bigint;
    expires_epoch bigint;
    current_epoch bigint;
    token_txid bigint;
    token_backend integer;
    authorization_revision bigint;
    operation_exists boolean;
    session_identity text := session_user;
BEGIN
    IF context_token IS NULL OR pg_catalog.length(context_token) > 8192 THEN
        RAISE EXCEPTION 'invalid RLS context token' USING ERRCODE = '28000';
    END IF;

    token_parts := pg_catalog.string_to_array(context_token, '.');
    IF pg_catalog.cardinality(token_parts) <> 2
       OR token_parts[1] = ''
       OR token_parts[2] = '' THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END IF;

    BEGIN
        payload_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[1], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[1]) % 4) % 4),
            'base64'
        );
        signature_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[2], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[2]) % 4) % 4),
            'base64'
        );
        payload_text := pg_catalog.convert_from(payload_bytes, 'UTF8');
        fields := pg_catalog.string_to_array(payload_text, '|');
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END;

    IF pg_catalog.cardinality(fields) <> 19
       OR fields[1] <> 'v1'
       OR fields[2] IS NULL
       OR fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[4] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[5] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[6] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[7] !~ '^[a-z][a-z0-9_]{0,62}$'
       OR fields[8] !~ '^[a-z][a-z0-9_]{0,31}$'
       OR fields[9] NOT IN ('student', 'actor', 'service', 'system_operation')
       OR fields[10] IS NULL
       OR fields[11] IS NULL
       OR fields[12] IS NULL
       OR fields[13] IS NULL
       OR fields[14] IS NULL
       OR fields[17] !~ '^[A-Za-z0-9_-]{16,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context claims' USING ERRCODE = '28000';
    END IF;

    IF fields[2] !~ '^[A-Za-z0-9._-]{1,64}$'
       OR fields[10] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[11] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[13] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[14] !~ '^[A-Za-z0-9._:-]{0,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context identity claim' USING ERRCODE = '28000';
    END IF;

    IF fields[5] <> expected_audience
       OR fields[6] <> expected_schema
       OR fields[7] <> expected_resource
       OR fields[8] <> expected_action
       OR fields[9] <> expected_context_type THEN
        RAISE EXCEPTION 'RLS context scope mismatch' USING ERRCODE = '28000';
    END IF;

    IF (session_identity = 'auth_runtime' AND fields[4] <> 'auth-service')
       OR (session_identity = 'user_runtime' AND fields[4] <> 'user-service')
       OR (session_identity = 'lessons_runtime' AND fields[4] <> 'lessons-service')
       OR (session_identity = 'user_system' AND fields[4] <> 'user-system')
       OR (session_identity = 'lessons_system' AND fields[4] <> 'lessons-system')
       OR session_identity NOT IN (
           'auth_runtime', 'user_runtime', 'lessons_runtime',
           'user_system', 'lessons_system'
       ) THEN
        RAISE EXCEPTION 'RLS context caller does not match database identity' USING ERRCODE = '28000';
    END IF;

    IF (fields[9] = 'student' AND (fields[3] <> 'user' OR fields[10] = ''))
       OR (fields[9] = 'actor' AND
           (fields[3] <> 'auth' OR fields[11] = '' OR fields[12] !~ '^[1-9][0-9]*$'))
       OR (fields[9] = 'system_operation' AND
           (fields[3] <> 'platform' OR fields[10] = ''))
       OR (fields[9] = 'service' AND fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')) THEN
        RAISE EXCEPTION 'RLS context issuer/type mismatch' USING ERRCODE = '28000';
    END IF;

    IF fields[12] <> '' AND fields[12] !~ '^[0-9]+$' THEN
        RAISE EXCEPTION 'invalid RLS authorization revision' USING ERRCODE = '28000';
    END IF;
    authorization_revision := CASE WHEN fields[12] = '' THEN 0 ELSE fields[12]::bigint END;

    BEGIN
        token_txid := fields[15]::bigint;
        token_backend := fields[16]::integer;
        issued_epoch := fields[18]::bigint;
        expires_epoch := fields[19]::bigint;
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context numeric claim' USING ERRCODE = '28000';
    END;

    IF token_txid <= 0
       OR token_backend <= 0
       OR token_txid <> pg_catalog.txid_current()
       OR token_backend <> pg_catalog.pg_backend_pid() THEN
        RAISE EXCEPTION 'RLS context transaction binding mismatch' USING ERRCODE = '28000';
    END IF;

    current_epoch := pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.clock_timestamp()))::bigint;
    IF issued_epoch <= 0
       OR expires_epoch <= issued_epoch
       OR expires_epoch - issued_epoch > 300
       OR issued_epoch > current_epoch + 30
       OR expires_epoch <= current_epoch THEN
        RAISE EXCEPTION 'RLS context is outside its validity window' USING ERRCODE = '28000';
    END IF;

    SELECT *
      INTO context_key
      FROM platform.security_context_keys
     WHERE key_id = fields[2]
       AND revoked_at IS NULL
       AND valid_from <= pg_catalog.clock_timestamp()
       AND (valid_until IS NULL OR valid_until > pg_catalog.clock_timestamp());

    IF NOT FOUND THEN
        RAISE EXCEPTION 'RLS context signing key is not active' USING ERRCODE = '28000';
    END IF;

    expected_signature := platform.hmac(payload_bytes, context_key.key_material, 'sha256');
    IF pg_catalog.octet_length(signature_bytes) <> 32
       OR NOT platform.secure_bytea_equal(expected_signature, signature_bytes) THEN
        RAISE EXCEPTION 'RLS context signature is invalid' USING ERRCODE = '28000';
    END IF;

    IF fields[9] = 'system_operation' THEN
        SELECT EXISTS (
            SELECT 1
              FROM platform.security_context_system_operations operation
             WHERE operation.operation_code = fields[10]
               AND operation.caller = fields[4]
               AND operation.audience = fields[5]
               AND operation.schema_name = fields[6]
               AND operation.resource = fields[7]
               AND operation.action = fields[8]
               AND operation.valid_from <= pg_catalog.clock_timestamp()
               AND (operation.valid_until IS NULL OR operation.valid_until > pg_catalog.clock_timestamp())
        ) INTO operation_exists;
        IF NOT operation_exists THEN
            RAISE EXCEPTION 'RLS system operation is not registered' USING ERRCODE = '28000';
        END IF;
    END IF;

    RETURN pg_catalog.jsonb_build_object(
        'format_version', fields[1],
        'key_id', fields[2],
        'issuer', fields[3],
        'caller', fields[4],
        'audience', fields[5],
        'schema', fields[6],
        'resource', fields[7],
        'action', fields[8],
        'context_type', fields[9],
        'subject_id', fields[10],
        'actor_staff_id', fields[11],
        'authorization_revision', authorization_revision,
        'request_id', fields[13],
        'correlation_id', fields[14],
        'transaction_id', token_txid,
        'backend_pid', token_backend,
        'nonce', fields[17],
        'issued_at', pg_catalog.to_timestamp(issued_epoch),
        'expires_at', pg_catalog.to_timestamp(expires_epoch)
    );
END
$function$;
ALTER FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.current_rls_context(
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    context_token text;
BEGIN
    context_token := pg_catalog.current_setting('app.rls_context', true);
    IF context_token IS NULL OR context_token = '' THEN
        RAISE EXCEPTION 'signed RLS context is required' USING ERRCODE = '28000';
    END IF;

    RETURN platform.verify_rls_context(
        context_token,
        expected_audience,
        expected_schema,
        expected_resource,
        expected_action,
        expected_context_type
    );
END
$function$;
ALTER FUNCTION platform.current_rls_context(text, text, text, text, text)
    OWNER TO platform_owner;

CREATE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    previous_valid_until timestamptz DEFAULT NULL
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    existing_key bytea;
    existing_revoked timestamptz;
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may provision keys' USING ERRCODE = '42501';
    END IF;
    IF requested_key_id IS NULL
       OR requested_key_id !~ '^[A-Za-z0-9._-]{1,64}$'
       OR requested_key_material IS NULL
       OR pg_catalog.octet_length(requested_key_material) <> 32 THEN
        RAISE EXCEPTION 'invalid Platform context key material';
    END IF;
    IF previous_valid_until IS NOT NULL
       AND (previous_valid_until <= pg_catalog.clock_timestamp()
            OR previous_valid_until > pg_catalog.clock_timestamp() + interval '15 minutes') THEN
        RAISE EXCEPTION 'previous key overlap must be within fifteen minutes';
    END IF;

    SELECT key_material, revoked_at
      INTO existing_key, existing_revoked
      FROM platform.security_context_keys
     WHERE key_id = requested_key_id;
    IF FOUND THEN
        IF existing_revoked IS NOT NULL
           OR NOT platform.secure_bytea_equal(existing_key, requested_key_material) THEN
            RAISE EXCEPTION 'Platform context key ID is already bound to different material';
        END IF;
        RETURN false;
    END IF;

    IF previous_valid_until IS NULL THEN
        UPDATE platform.security_context_keys
           SET valid_until = pg_catalog.clock_timestamp()
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    ELSE
        UPDATE platform.security_context_keys
           SET valid_until = previous_valid_until
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    END IF;

    INSERT INTO platform.security_context_keys(key_id, key_material)
    VALUES (requested_key_id, requested_key_material);
    RETURN true;
END
$function$;
ALTER FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.revoke_security_context_key(requested_key_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may revoke keys' USING ERRCODE = '42501';
    END IF;
    UPDATE platform.security_context_keys
       SET revoked_at = pg_catalog.clock_timestamp(),
           valid_until = pg_catalog.clock_timestamp()
     WHERE key_id = requested_key_id
       AND revoked_at IS NULL;
    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.revoke_security_context_key(text)
    OWNER TO platform_context_verifier;

CREATE TABLE platform.audit_events (
    source_service text NOT NULL,
    event_id uuid NOT NULL,
    schema_version integer NOT NULL,
    actor_type text NOT NULL,
    actor_id text,
    request_id text,
    correlation_id text,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (source_service, event_id),
    CONSTRAINT platform_audit_source CHECK (source_service IN ('auth', 'user', 'lessons', 'platform')),
    CONSTRAINT platform_audit_schema_version CHECK (schema_version > 0),
    CONSTRAINT platform_audit_actor_type CHECK (actor_type IN ('staff', 'student', 'service', 'system')),
    CONSTRAINT platform_audit_action_length CHECK (pg_catalog.length(action) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_entity_type_length CHECK (pg_catalog.length(entity_type) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_details_size CHECK (pg_catalog.pg_column_size(details) <= 16384)
);
ALTER TABLE platform.audit_events OWNER TO platform_audit_writer;
CREATE INDEX platform_audit_actor_time_idx
    ON platform.audit_events (actor_type, actor_id, recorded_at DESC);
CREATE INDEX platform_audit_entity_time_idx
    ON platform.audit_events (entity_type, entity_id, recorded_at DESC);
CREATE INDEX platform_audit_action_time_idx
    ON platform.audit_events (action, recorded_at DESC);

CREATE FUNCTION platform.reject_audit_mutation()
RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    RAISE EXCEPTION 'Platform audit ledger is append-only' USING ERRCODE = '55000';
END
$function$;
ALTER FUNCTION platform.reject_audit_mutation() OWNER TO platform_audit_writer;

CREATE TRIGGER platform_audit_no_update_delete
    BEFORE UPDATE OR DELETE ON platform.audit_events
    FOR EACH ROW EXECUTE FUNCTION platform.reject_audit_mutation();
CREATE TRIGGER platform_audit_no_truncate
    BEFORE TRUNCATE ON platform.audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION platform.reject_audit_mutation();

CREATE FUNCTION platform.append_audit_event(
    requested_event_id uuid,
    requested_source_service text,
    requested_schema_version integer,
    requested_actor_type text,
    requested_actor_id text,
    requested_request_id text,
    requested_correlation_id text,
    requested_action text,
    requested_entity_type text,
    requested_entity_id text,
    requested_details jsonb
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_audit_ingestor' THEN
        RAISE EXCEPTION 'only the Platform audit ingestor may append events' USING ERRCODE = '42501';
    END IF;
    IF requested_event_id IS NULL
       OR requested_source_service NOT IN ('auth', 'user', 'lessons', 'platform')
       OR requested_schema_version IS NULL OR requested_schema_version <= 0
       OR requested_actor_type NOT IN ('staff', 'student', 'service', 'system')
       OR requested_action IS NULL OR pg_catalog.length(requested_action) NOT BETWEEN 1 AND 128
       OR requested_entity_type IS NULL OR pg_catalog.length(requested_entity_type) NOT BETWEEN 1 AND 128
       OR requested_details IS NULL
       OR pg_catalog.pg_column_size(requested_details) > 16384 THEN
        RAISE EXCEPTION 'invalid Platform audit event';
    END IF;

    INSERT INTO platform.audit_events(
        source_service, event_id, schema_version, actor_type, actor_id,
        request_id, correlation_id, action, entity_type, entity_id, details
    )
    VALUES (
        requested_source_service, requested_event_id, requested_schema_version,
        requested_actor_type, requested_actor_id, requested_request_id,
        requested_correlation_id, requested_action, requested_entity_type,
        requested_entity_id, requested_details
    )
    ON CONFLICT (source_service, event_id) DO NOTHING;

    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    OWNER TO platform_audit_writer;

-- The runtime roles may only call the verifier; they cannot read keys,
-- modify the system-operation registry, or access the central audit ledger.
REVOKE ALL ON ALL TABLES IN SCHEMA platform FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA platform FROM PUBLIC;

GRANT USAGE ON SCHEMA platform TO auth_runtime, user_runtime, user_system,
    lessons_runtime, lessons_system, platform_key_provisioner, platform_audit_ingestor;
GRANT EXECUTE ON FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.current_rls_context(text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.revoke_security_context_key(text)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    TO platform_audit_ingestor;

REVOKE ALL ON platform.security_context_keys FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.security_context_system_operations FROM PUBLIC, auth_runtime,
    user_runtime, user_system, lessons_runtime, lessons_system,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.audit_events FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
),
    CONSTRAINT security_context_system_operations_caller_format
        CHECK (caller ~ '^[a-z][a-z0-9_-]{0,62}

CREATE FUNCTION platform.secure_bytea_equal(left_value bytea, right_value bytea)
RETURNS boolean
LANGUAGE plpgsql
IMMUTABLE
STRICT
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    offset_value integer;
    difference integer := 0;
    value_length integer;
BEGIN
    value_length := pg_catalog.octet_length(left_value);
    IF value_length <> pg_catalog.octet_length(right_value) THEN
        RETURN false;
    END IF;

    IF value_length = 0 THEN
        RETURN true;
    END IF;

    FOR offset_value IN 0..value_length - 1 LOOP
        difference := difference |
            (pg_catalog.get_byte(left_value, offset_value) #
             pg_catalog.get_byte(right_value, offset_value));
    END LOOP;

    RETURN difference = 0;
END
$function$;
ALTER FUNCTION platform.secure_bytea_equal(bytea, bytea) OWNER TO platform_context_verifier;

CREATE FUNCTION platform.verify_rls_context(
    context_token text,
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    token_parts text[];
    payload_bytes bytea;
    signature_bytes bytea;
    payload_text text;
    fields text[];
    context_key platform.security_context_keys%ROWTYPE;
    expected_signature bytea;
    issued_epoch bigint;
    expires_epoch bigint;
    current_epoch bigint;
    token_txid bigint;
    token_backend integer;
    authorization_revision bigint;
    operation_exists boolean;
    session_identity text := session_user;
BEGIN
    IF context_token IS NULL OR pg_catalog.length(context_token) > 8192 THEN
        RAISE EXCEPTION 'invalid RLS context token' USING ERRCODE = '28000';
    END IF;

    token_parts := pg_catalog.string_to_array(context_token, '.');
    IF pg_catalog.cardinality(token_parts) <> 2
       OR token_parts[1] = ''
       OR token_parts[2] = '' THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END IF;

    BEGIN
        payload_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[1], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[1]) % 4) % 4),
            'base64'
        );
        signature_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[2], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[2]) % 4) % 4),
            'base64'
        );
        payload_text := pg_catalog.convert_from(payload_bytes, 'UTF8');
        fields := pg_catalog.string_to_array(payload_text, '|');
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END;

    IF pg_catalog.cardinality(fields) <> 19
       OR fields[1] <> 'v1'
       OR fields[2] IS NULL
       OR fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[4] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[5] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[6] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[7] !~ '^[a-z][a-z0-9_]{0,62}$'
       OR fields[8] !~ '^[a-z][a-z0-9_]{0,31}$'
       OR fields[9] NOT IN ('student', 'actor', 'service', 'system_operation')
       OR fields[10] IS NULL
       OR fields[11] IS NULL
       OR fields[12] IS NULL
       OR fields[13] IS NULL
       OR fields[14] IS NULL
       OR fields[17] !~ '^[A-Za-z0-9_-]{16,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context claims' USING ERRCODE = '28000';
    END IF;

    IF fields[2] !~ '^[A-Za-z0-9._-]{1,64}$'
       OR fields[10] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[11] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[13] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[14] !~ '^[A-Za-z0-9._:-]{0,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context identity claim' USING ERRCODE = '28000';
    END IF;

    IF fields[5] <> expected_audience
       OR fields[6] <> expected_schema
       OR fields[7] <> expected_resource
       OR fields[8] <> expected_action
       OR fields[9] <> expected_context_type THEN
        RAISE EXCEPTION 'RLS context scope mismatch' USING ERRCODE = '28000';
    END IF;

    IF (session_identity = 'auth_runtime' AND fields[4] <> 'auth-service')
       OR (session_identity = 'user_runtime' AND fields[4] <> 'user-service')
       OR (session_identity = 'lessons_runtime' AND fields[4] <> 'lessons-service')
       OR (session_identity = 'user_system' AND fields[4] <> 'user-system')
       OR (session_identity = 'lessons_system' AND fields[4] <> 'lessons-system')
       OR session_identity NOT IN (
           'auth_runtime', 'user_runtime', 'lessons_runtime',
           'user_system', 'lessons_system'
       ) THEN
        RAISE EXCEPTION 'RLS context caller does not match database identity' USING ERRCODE = '28000';
    END IF;

    IF (fields[9] = 'student' AND (fields[3] <> 'user' OR fields[10] = ''))
       OR (fields[9] = 'actor' AND
           (fields[3] <> 'auth' OR fields[11] = '' OR fields[12] !~ '^[1-9][0-9]*$'))
       OR (fields[9] = 'system_operation' AND
           (fields[3] <> 'platform' OR fields[10] = ''))
       OR (fields[9] = 'service' AND fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')) THEN
        RAISE EXCEPTION 'RLS context issuer/type mismatch' USING ERRCODE = '28000';
    END IF;

    IF fields[12] <> '' AND fields[12] !~ '^[0-9]+$' THEN
        RAISE EXCEPTION 'invalid RLS authorization revision' USING ERRCODE = '28000';
    END IF;
    authorization_revision := CASE WHEN fields[12] = '' THEN 0 ELSE fields[12]::bigint END;

    BEGIN
        token_txid := fields[15]::bigint;
        token_backend := fields[16]::integer;
        issued_epoch := fields[18]::bigint;
        expires_epoch := fields[19]::bigint;
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context numeric claim' USING ERRCODE = '28000';
    END;

    IF token_txid <= 0
       OR token_backend <= 0
       OR token_txid <> pg_catalog.txid_current()
       OR token_backend <> pg_catalog.pg_backend_pid() THEN
        RAISE EXCEPTION 'RLS context transaction binding mismatch' USING ERRCODE = '28000';
    END IF;

    current_epoch := pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.clock_timestamp()))::bigint;
    IF issued_epoch <= 0
       OR expires_epoch <= issued_epoch
       OR expires_epoch - issued_epoch > 300
       OR issued_epoch > current_epoch + 30
       OR expires_epoch <= current_epoch THEN
        RAISE EXCEPTION 'RLS context is outside its validity window' USING ERRCODE = '28000';
    END IF;

    SELECT *
      INTO context_key
      FROM platform.security_context_keys
     WHERE key_id = fields[2]
       AND revoked_at IS NULL
       AND valid_from <= pg_catalog.clock_timestamp()
       AND (valid_until IS NULL OR valid_until > pg_catalog.clock_timestamp());

    IF NOT FOUND THEN
        RAISE EXCEPTION 'RLS context signing key is not active' USING ERRCODE = '28000';
    END IF;

    expected_signature := platform.hmac(payload_bytes, context_key.key_material, 'sha256');
    IF pg_catalog.octet_length(signature_bytes) <> 32
       OR NOT platform.secure_bytea_equal(expected_signature, signature_bytes) THEN
        RAISE EXCEPTION 'RLS context signature is invalid' USING ERRCODE = '28000';
    END IF;

    IF fields[9] = 'system_operation' THEN
        SELECT EXISTS (
            SELECT 1
              FROM platform.security_context_system_operations operation
             WHERE operation.operation_code = fields[10]
               AND operation.caller = fields[4]
               AND operation.audience = fields[5]
               AND operation.schema_name = fields[6]
               AND operation.resource = fields[7]
               AND operation.action = fields[8]
               AND operation.valid_from <= pg_catalog.clock_timestamp()
               AND (operation.valid_until IS NULL OR operation.valid_until > pg_catalog.clock_timestamp())
        ) INTO operation_exists;
        IF NOT operation_exists THEN
            RAISE EXCEPTION 'RLS system operation is not registered' USING ERRCODE = '28000';
        END IF;
    END IF;

    RETURN pg_catalog.jsonb_build_object(
        'format_version', fields[1],
        'key_id', fields[2],
        'issuer', fields[3],
        'caller', fields[4],
        'audience', fields[5],
        'schema', fields[6],
        'resource', fields[7],
        'action', fields[8],
        'context_type', fields[9],
        'subject_id', fields[10],
        'actor_staff_id', fields[11],
        'authorization_revision', authorization_revision,
        'request_id', fields[13],
        'correlation_id', fields[14],
        'transaction_id', token_txid,
        'backend_pid', token_backend,
        'nonce', fields[17],
        'issued_at', pg_catalog.to_timestamp(issued_epoch),
        'expires_at', pg_catalog.to_timestamp(expires_epoch)
    );
END
$function$;
ALTER FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.current_rls_context(
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    context_token text;
BEGIN
    context_token := pg_catalog.current_setting('app.rls_context', true);
    IF context_token IS NULL OR context_token = '' THEN
        RAISE EXCEPTION 'signed RLS context is required' USING ERRCODE = '28000';
    END IF;

    RETURN platform.verify_rls_context(
        context_token,
        expected_audience,
        expected_schema,
        expected_resource,
        expected_action,
        expected_context_type
    );
END
$function$;
ALTER FUNCTION platform.current_rls_context(text, text, text, text, text)
    OWNER TO platform_owner;

CREATE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    previous_valid_until timestamptz DEFAULT NULL
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    existing_key bytea;
    existing_revoked timestamptz;
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may provision keys' USING ERRCODE = '42501';
    END IF;
    IF requested_key_id IS NULL
       OR requested_key_id !~ '^[A-Za-z0-9._-]{1,64}$'
       OR requested_key_material IS NULL
       OR pg_catalog.octet_length(requested_key_material) <> 32 THEN
        RAISE EXCEPTION 'invalid Platform context key material';
    END IF;
    IF previous_valid_until IS NOT NULL
       AND (previous_valid_until <= pg_catalog.clock_timestamp()
            OR previous_valid_until > pg_catalog.clock_timestamp() + interval '15 minutes') THEN
        RAISE EXCEPTION 'previous key overlap must be within fifteen minutes';
    END IF;

    SELECT key_material, revoked_at
      INTO existing_key, existing_revoked
      FROM platform.security_context_keys
     WHERE key_id = requested_key_id;
    IF FOUND THEN
        IF existing_revoked IS NOT NULL
           OR NOT platform.secure_bytea_equal(existing_key, requested_key_material) THEN
            RAISE EXCEPTION 'Platform context key ID is already bound to different material';
        END IF;
        RETURN false;
    END IF;

    IF previous_valid_until IS NULL THEN
        UPDATE platform.security_context_keys
           SET valid_until = pg_catalog.clock_timestamp()
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    ELSE
        UPDATE platform.security_context_keys
           SET valid_until = previous_valid_until
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    END IF;

    INSERT INTO platform.security_context_keys(key_id, key_material)
    VALUES (requested_key_id, requested_key_material);
    RETURN true;
END
$function$;
ALTER FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.revoke_security_context_key(requested_key_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may revoke keys' USING ERRCODE = '42501';
    END IF;
    UPDATE platform.security_context_keys
       SET revoked_at = pg_catalog.clock_timestamp(),
           valid_until = pg_catalog.clock_timestamp()
     WHERE key_id = requested_key_id
       AND revoked_at IS NULL;
    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.revoke_security_context_key(text)
    OWNER TO platform_context_verifier;

CREATE TABLE platform.audit_events (
    source_service text NOT NULL,
    event_id uuid NOT NULL,
    schema_version integer NOT NULL,
    actor_type text NOT NULL,
    actor_id text,
    request_id text,
    correlation_id text,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (source_service, event_id),
    CONSTRAINT platform_audit_source CHECK (source_service IN ('auth', 'user', 'lessons', 'platform')),
    CONSTRAINT platform_audit_schema_version CHECK (schema_version > 0),
    CONSTRAINT platform_audit_actor_type CHECK (actor_type IN ('staff', 'student', 'service', 'system')),
    CONSTRAINT platform_audit_action_length CHECK (pg_catalog.length(action) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_entity_type_length CHECK (pg_catalog.length(entity_type) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_details_size CHECK (pg_catalog.pg_column_size(details) <= 16384)
);
ALTER TABLE platform.audit_events OWNER TO platform_audit_writer;
CREATE INDEX platform_audit_actor_time_idx
    ON platform.audit_events (actor_type, actor_id, recorded_at DESC);
CREATE INDEX platform_audit_entity_time_idx
    ON platform.audit_events (entity_type, entity_id, recorded_at DESC);
CREATE INDEX platform_audit_action_time_idx
    ON platform.audit_events (action, recorded_at DESC);

CREATE FUNCTION platform.reject_audit_mutation()
RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    RAISE EXCEPTION 'Platform audit ledger is append-only' USING ERRCODE = '55000';
END
$function$;
ALTER FUNCTION platform.reject_audit_mutation() OWNER TO platform_audit_writer;

CREATE TRIGGER platform_audit_no_update_delete
    BEFORE UPDATE OR DELETE ON platform.audit_events
    FOR EACH ROW EXECUTE FUNCTION platform.reject_audit_mutation();
CREATE TRIGGER platform_audit_no_truncate
    BEFORE TRUNCATE ON platform.audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION platform.reject_audit_mutation();

CREATE FUNCTION platform.append_audit_event(
    requested_event_id uuid,
    requested_source_service text,
    requested_schema_version integer,
    requested_actor_type text,
    requested_actor_id text,
    requested_request_id text,
    requested_correlation_id text,
    requested_action text,
    requested_entity_type text,
    requested_entity_id text,
    requested_details jsonb
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_audit_ingestor' THEN
        RAISE EXCEPTION 'only the Platform audit ingestor may append events' USING ERRCODE = '42501';
    END IF;
    IF requested_event_id IS NULL
       OR requested_source_service NOT IN ('auth', 'user', 'lessons', 'platform')
       OR requested_schema_version IS NULL OR requested_schema_version <= 0
       OR requested_actor_type NOT IN ('staff', 'student', 'service', 'system')
       OR requested_action IS NULL OR pg_catalog.length(requested_action) NOT BETWEEN 1 AND 128
       OR requested_entity_type IS NULL OR pg_catalog.length(requested_entity_type) NOT BETWEEN 1 AND 128
       OR requested_details IS NULL
       OR pg_catalog.pg_column_size(requested_details) > 16384 THEN
        RAISE EXCEPTION 'invalid Platform audit event';
    END IF;

    INSERT INTO platform.audit_events(
        source_service, event_id, schema_version, actor_type, actor_id,
        request_id, correlation_id, action, entity_type, entity_id, details
    )
    VALUES (
        requested_source_service, requested_event_id, requested_schema_version,
        requested_actor_type, requested_actor_id, requested_request_id,
        requested_correlation_id, requested_action, requested_entity_type,
        requested_entity_id, requested_details
    )
    ON CONFLICT (source_service, event_id) DO NOTHING;

    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    OWNER TO platform_audit_writer;

-- The runtime roles may only call the verifier; they cannot read keys,
-- modify the system-operation registry, or access the central audit ledger.
REVOKE ALL ON ALL TABLES IN SCHEMA platform FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA platform FROM PUBLIC;

GRANT USAGE ON SCHEMA platform TO auth_runtime, user_runtime, user_system,
    lessons_runtime, lessons_system, platform_key_provisioner, platform_audit_ingestor;
GRANT EXECUTE ON FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.current_rls_context(text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.revoke_security_context_key(text)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    TO platform_audit_ingestor;

REVOKE ALL ON platform.security_context_keys FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.security_context_system_operations FROM PUBLIC, auth_runtime,
    user_runtime, user_system, lessons_runtime, lessons_system,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.audit_events FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
),
    CONSTRAINT security_context_system_operations_audience_format
        CHECK (audience ~ '^[a-z][a-z0-9_-]{0,62}

CREATE FUNCTION platform.secure_bytea_equal(left_value bytea, right_value bytea)
RETURNS boolean
LANGUAGE plpgsql
IMMUTABLE
STRICT
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    offset_value integer;
    difference integer := 0;
    value_length integer;
BEGIN
    value_length := pg_catalog.octet_length(left_value);
    IF value_length <> pg_catalog.octet_length(right_value) THEN
        RETURN false;
    END IF;

    IF value_length = 0 THEN
        RETURN true;
    END IF;

    FOR offset_value IN 0..value_length - 1 LOOP
        difference := difference |
            (pg_catalog.get_byte(left_value, offset_value) #
             pg_catalog.get_byte(right_value, offset_value));
    END LOOP;

    RETURN difference = 0;
END
$function$;
ALTER FUNCTION platform.secure_bytea_equal(bytea, bytea) OWNER TO platform_context_verifier;

CREATE FUNCTION platform.verify_rls_context(
    context_token text,
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    token_parts text[];
    payload_bytes bytea;
    signature_bytes bytea;
    payload_text text;
    fields text[];
    context_key platform.security_context_keys%ROWTYPE;
    expected_signature bytea;
    issued_epoch bigint;
    expires_epoch bigint;
    current_epoch bigint;
    token_txid bigint;
    token_backend integer;
    authorization_revision bigint;
    operation_exists boolean;
    session_identity text := session_user;
BEGIN
    IF context_token IS NULL OR pg_catalog.length(context_token) > 8192 THEN
        RAISE EXCEPTION 'invalid RLS context token' USING ERRCODE = '28000';
    END IF;

    token_parts := pg_catalog.string_to_array(context_token, '.');
    IF pg_catalog.cardinality(token_parts) <> 2
       OR token_parts[1] = ''
       OR token_parts[2] = '' THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END IF;

    BEGIN
        payload_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[1], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[1]) % 4) % 4),
            'base64'
        );
        signature_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[2], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[2]) % 4) % 4),
            'base64'
        );
        payload_text := pg_catalog.convert_from(payload_bytes, 'UTF8');
        fields := pg_catalog.string_to_array(payload_text, '|');
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END;

    IF pg_catalog.cardinality(fields) <> 19
       OR fields[1] <> 'v1'
       OR fields[2] IS NULL
       OR fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[4] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[5] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[6] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[7] !~ '^[a-z][a-z0-9_]{0,62}$'
       OR fields[8] !~ '^[a-z][a-z0-9_]{0,31}$'
       OR fields[9] NOT IN ('student', 'actor', 'service', 'system_operation')
       OR fields[10] IS NULL
       OR fields[11] IS NULL
       OR fields[12] IS NULL
       OR fields[13] IS NULL
       OR fields[14] IS NULL
       OR fields[17] !~ '^[A-Za-z0-9_-]{16,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context claims' USING ERRCODE = '28000';
    END IF;

    IF fields[2] !~ '^[A-Za-z0-9._-]{1,64}$'
       OR fields[10] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[11] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[13] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[14] !~ '^[A-Za-z0-9._:-]{0,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context identity claim' USING ERRCODE = '28000';
    END IF;

    IF fields[5] <> expected_audience
       OR fields[6] <> expected_schema
       OR fields[7] <> expected_resource
       OR fields[8] <> expected_action
       OR fields[9] <> expected_context_type THEN
        RAISE EXCEPTION 'RLS context scope mismatch' USING ERRCODE = '28000';
    END IF;

    IF (session_identity = 'auth_runtime' AND fields[4] <> 'auth-service')
       OR (session_identity = 'user_runtime' AND fields[4] <> 'user-service')
       OR (session_identity = 'lessons_runtime' AND fields[4] <> 'lessons-service')
       OR (session_identity = 'user_system' AND fields[4] <> 'user-system')
       OR (session_identity = 'lessons_system' AND fields[4] <> 'lessons-system')
       OR session_identity NOT IN (
           'auth_runtime', 'user_runtime', 'lessons_runtime',
           'user_system', 'lessons_system'
       ) THEN
        RAISE EXCEPTION 'RLS context caller does not match database identity' USING ERRCODE = '28000';
    END IF;

    IF (fields[9] = 'student' AND (fields[3] <> 'user' OR fields[10] = ''))
       OR (fields[9] = 'actor' AND
           (fields[3] <> 'auth' OR fields[11] = '' OR fields[12] !~ '^[1-9][0-9]*$'))
       OR (fields[9] = 'system_operation' AND
           (fields[3] <> 'platform' OR fields[10] = ''))
       OR (fields[9] = 'service' AND fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')) THEN
        RAISE EXCEPTION 'RLS context issuer/type mismatch' USING ERRCODE = '28000';
    END IF;

    IF fields[12] <> '' AND fields[12] !~ '^[0-9]+$' THEN
        RAISE EXCEPTION 'invalid RLS authorization revision' USING ERRCODE = '28000';
    END IF;
    authorization_revision := CASE WHEN fields[12] = '' THEN 0 ELSE fields[12]::bigint END;

    BEGIN
        token_txid := fields[15]::bigint;
        token_backend := fields[16]::integer;
        issued_epoch := fields[18]::bigint;
        expires_epoch := fields[19]::bigint;
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context numeric claim' USING ERRCODE = '28000';
    END;

    IF token_txid <= 0
       OR token_backend <= 0
       OR token_txid <> pg_catalog.txid_current()
       OR token_backend <> pg_catalog.pg_backend_pid() THEN
        RAISE EXCEPTION 'RLS context transaction binding mismatch' USING ERRCODE = '28000';
    END IF;

    current_epoch := pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.clock_timestamp()))::bigint;
    IF issued_epoch <= 0
       OR expires_epoch <= issued_epoch
       OR expires_epoch - issued_epoch > 300
       OR issued_epoch > current_epoch + 30
       OR expires_epoch <= current_epoch THEN
        RAISE EXCEPTION 'RLS context is outside its validity window' USING ERRCODE = '28000';
    END IF;

    SELECT *
      INTO context_key
      FROM platform.security_context_keys
     WHERE key_id = fields[2]
       AND revoked_at IS NULL
       AND valid_from <= pg_catalog.clock_timestamp()
       AND (valid_until IS NULL OR valid_until > pg_catalog.clock_timestamp());

    IF NOT FOUND THEN
        RAISE EXCEPTION 'RLS context signing key is not active' USING ERRCODE = '28000';
    END IF;

    expected_signature := platform.hmac(payload_bytes, context_key.key_material, 'sha256');
    IF pg_catalog.octet_length(signature_bytes) <> 32
       OR NOT platform.secure_bytea_equal(expected_signature, signature_bytes) THEN
        RAISE EXCEPTION 'RLS context signature is invalid' USING ERRCODE = '28000';
    END IF;

    IF fields[9] = 'system_operation' THEN
        SELECT EXISTS (
            SELECT 1
              FROM platform.security_context_system_operations operation
             WHERE operation.operation_code = fields[10]
               AND operation.caller = fields[4]
               AND operation.audience = fields[5]
               AND operation.schema_name = fields[6]
               AND operation.resource = fields[7]
               AND operation.action = fields[8]
               AND operation.valid_from <= pg_catalog.clock_timestamp()
               AND (operation.valid_until IS NULL OR operation.valid_until > pg_catalog.clock_timestamp())
        ) INTO operation_exists;
        IF NOT operation_exists THEN
            RAISE EXCEPTION 'RLS system operation is not registered' USING ERRCODE = '28000';
        END IF;
    END IF;

    RETURN pg_catalog.jsonb_build_object(
        'format_version', fields[1],
        'key_id', fields[2],
        'issuer', fields[3],
        'caller', fields[4],
        'audience', fields[5],
        'schema', fields[6],
        'resource', fields[7],
        'action', fields[8],
        'context_type', fields[9],
        'subject_id', fields[10],
        'actor_staff_id', fields[11],
        'authorization_revision', authorization_revision,
        'request_id', fields[13],
        'correlation_id', fields[14],
        'transaction_id', token_txid,
        'backend_pid', token_backend,
        'nonce', fields[17],
        'issued_at', pg_catalog.to_timestamp(issued_epoch),
        'expires_at', pg_catalog.to_timestamp(expires_epoch)
    );
END
$function$;
ALTER FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.current_rls_context(
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    context_token text;
BEGIN
    context_token := pg_catalog.current_setting('app.rls_context', true);
    IF context_token IS NULL OR context_token = '' THEN
        RAISE EXCEPTION 'signed RLS context is required' USING ERRCODE = '28000';
    END IF;

    RETURN platform.verify_rls_context(
        context_token,
        expected_audience,
        expected_schema,
        expected_resource,
        expected_action,
        expected_context_type
    );
END
$function$;
ALTER FUNCTION platform.current_rls_context(text, text, text, text, text)
    OWNER TO platform_owner;

CREATE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    previous_valid_until timestamptz DEFAULT NULL
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    existing_key bytea;
    existing_revoked timestamptz;
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may provision keys' USING ERRCODE = '42501';
    END IF;
    IF requested_key_id IS NULL
       OR requested_key_id !~ '^[A-Za-z0-9._-]{1,64}$'
       OR requested_key_material IS NULL
       OR pg_catalog.octet_length(requested_key_material) <> 32 THEN
        RAISE EXCEPTION 'invalid Platform context key material';
    END IF;
    IF previous_valid_until IS NOT NULL
       AND (previous_valid_until <= pg_catalog.clock_timestamp()
            OR previous_valid_until > pg_catalog.clock_timestamp() + interval '15 minutes') THEN
        RAISE EXCEPTION 'previous key overlap must be within fifteen minutes';
    END IF;

    SELECT key_material, revoked_at
      INTO existing_key, existing_revoked
      FROM platform.security_context_keys
     WHERE key_id = requested_key_id;
    IF FOUND THEN
        IF existing_revoked IS NOT NULL
           OR NOT platform.secure_bytea_equal(existing_key, requested_key_material) THEN
            RAISE EXCEPTION 'Platform context key ID is already bound to different material';
        END IF;
        RETURN false;
    END IF;

    IF previous_valid_until IS NULL THEN
        UPDATE platform.security_context_keys
           SET valid_until = pg_catalog.clock_timestamp()
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    ELSE
        UPDATE platform.security_context_keys
           SET valid_until = previous_valid_until
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    END IF;

    INSERT INTO platform.security_context_keys(key_id, key_material)
    VALUES (requested_key_id, requested_key_material);
    RETURN true;
END
$function$;
ALTER FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.revoke_security_context_key(requested_key_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may revoke keys' USING ERRCODE = '42501';
    END IF;
    UPDATE platform.security_context_keys
       SET revoked_at = pg_catalog.clock_timestamp(),
           valid_until = pg_catalog.clock_timestamp()
     WHERE key_id = requested_key_id
       AND revoked_at IS NULL;
    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.revoke_security_context_key(text)
    OWNER TO platform_context_verifier;

CREATE TABLE platform.audit_events (
    source_service text NOT NULL,
    event_id uuid NOT NULL,
    schema_version integer NOT NULL,
    actor_type text NOT NULL,
    actor_id text,
    request_id text,
    correlation_id text,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (source_service, event_id),
    CONSTRAINT platform_audit_source CHECK (source_service IN ('auth', 'user', 'lessons', 'platform')),
    CONSTRAINT platform_audit_schema_version CHECK (schema_version > 0),
    CONSTRAINT platform_audit_actor_type CHECK (actor_type IN ('staff', 'student', 'service', 'system')),
    CONSTRAINT platform_audit_action_length CHECK (pg_catalog.length(action) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_entity_type_length CHECK (pg_catalog.length(entity_type) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_details_size CHECK (pg_catalog.pg_column_size(details) <= 16384)
);
ALTER TABLE platform.audit_events OWNER TO platform_audit_writer;
CREATE INDEX platform_audit_actor_time_idx
    ON platform.audit_events (actor_type, actor_id, recorded_at DESC);
CREATE INDEX platform_audit_entity_time_idx
    ON platform.audit_events (entity_type, entity_id, recorded_at DESC);
CREATE INDEX platform_audit_action_time_idx
    ON platform.audit_events (action, recorded_at DESC);

CREATE FUNCTION platform.reject_audit_mutation()
RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    RAISE EXCEPTION 'Platform audit ledger is append-only' USING ERRCODE = '55000';
END
$function$;
ALTER FUNCTION platform.reject_audit_mutation() OWNER TO platform_audit_writer;

CREATE TRIGGER platform_audit_no_update_delete
    BEFORE UPDATE OR DELETE ON platform.audit_events
    FOR EACH ROW EXECUTE FUNCTION platform.reject_audit_mutation();
CREATE TRIGGER platform_audit_no_truncate
    BEFORE TRUNCATE ON platform.audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION platform.reject_audit_mutation();

CREATE FUNCTION platform.append_audit_event(
    requested_event_id uuid,
    requested_source_service text,
    requested_schema_version integer,
    requested_actor_type text,
    requested_actor_id text,
    requested_request_id text,
    requested_correlation_id text,
    requested_action text,
    requested_entity_type text,
    requested_entity_id text,
    requested_details jsonb
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_audit_ingestor' THEN
        RAISE EXCEPTION 'only the Platform audit ingestor may append events' USING ERRCODE = '42501';
    END IF;
    IF requested_event_id IS NULL
       OR requested_source_service NOT IN ('auth', 'user', 'lessons', 'platform')
       OR requested_schema_version IS NULL OR requested_schema_version <= 0
       OR requested_actor_type NOT IN ('staff', 'student', 'service', 'system')
       OR requested_action IS NULL OR pg_catalog.length(requested_action) NOT BETWEEN 1 AND 128
       OR requested_entity_type IS NULL OR pg_catalog.length(requested_entity_type) NOT BETWEEN 1 AND 128
       OR requested_details IS NULL
       OR pg_catalog.pg_column_size(requested_details) > 16384 THEN
        RAISE EXCEPTION 'invalid Platform audit event';
    END IF;

    INSERT INTO platform.audit_events(
        source_service, event_id, schema_version, actor_type, actor_id,
        request_id, correlation_id, action, entity_type, entity_id, details
    )
    VALUES (
        requested_source_service, requested_event_id, requested_schema_version,
        requested_actor_type, requested_actor_id, requested_request_id,
        requested_correlation_id, requested_action, requested_entity_type,
        requested_entity_id, requested_details
    )
    ON CONFLICT (source_service, event_id) DO NOTHING;

    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    OWNER TO platform_audit_writer;

-- The runtime roles may only call the verifier; they cannot read keys,
-- modify the system-operation registry, or access the central audit ledger.
REVOKE ALL ON ALL TABLES IN SCHEMA platform FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA platform FROM PUBLIC;

GRANT USAGE ON SCHEMA platform TO auth_runtime, user_runtime, user_system,
    lessons_runtime, lessons_system, platform_key_provisioner, platform_audit_ingestor;
GRANT EXECUTE ON FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.current_rls_context(text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.revoke_security_context_key(text)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    TO platform_audit_ingestor;

REVOKE ALL ON platform.security_context_keys FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.security_context_system_operations FROM PUBLIC, auth_runtime,
    user_runtime, user_system, lessons_runtime, lessons_system,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.audit_events FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
),
    CONSTRAINT security_context_system_operations_schema
        CHECK (schema_name IN ('auth', 'user', 'lessons', 'platform')),
    CONSTRAINT security_context_system_operations_resource
        CHECK (resource ~ '^[a-z][a-z0-9_]{0,62}

CREATE FUNCTION platform.secure_bytea_equal(left_value bytea, right_value bytea)
RETURNS boolean
LANGUAGE plpgsql
IMMUTABLE
STRICT
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    offset_value integer;
    difference integer := 0;
    value_length integer;
BEGIN
    value_length := pg_catalog.octet_length(left_value);
    IF value_length <> pg_catalog.octet_length(right_value) THEN
        RETURN false;
    END IF;

    IF value_length = 0 THEN
        RETURN true;
    END IF;

    FOR offset_value IN 0..value_length - 1 LOOP
        difference := difference |
            (pg_catalog.get_byte(left_value, offset_value) #
             pg_catalog.get_byte(right_value, offset_value));
    END LOOP;

    RETURN difference = 0;
END
$function$;
ALTER FUNCTION platform.secure_bytea_equal(bytea, bytea) OWNER TO platform_context_verifier;

CREATE FUNCTION platform.verify_rls_context(
    context_token text,
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    token_parts text[];
    payload_bytes bytea;
    signature_bytes bytea;
    payload_text text;
    fields text[];
    context_key platform.security_context_keys%ROWTYPE;
    expected_signature bytea;
    issued_epoch bigint;
    expires_epoch bigint;
    current_epoch bigint;
    token_txid bigint;
    token_backend integer;
    authorization_revision bigint;
    operation_exists boolean;
    session_identity text := session_user;
BEGIN
    IF context_token IS NULL OR pg_catalog.length(context_token) > 8192 THEN
        RAISE EXCEPTION 'invalid RLS context token' USING ERRCODE = '28000';
    END IF;

    token_parts := pg_catalog.string_to_array(context_token, '.');
    IF pg_catalog.cardinality(token_parts) <> 2
       OR token_parts[1] = ''
       OR token_parts[2] = '' THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END IF;

    BEGIN
        payload_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[1], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[1]) % 4) % 4),
            'base64'
        );
        signature_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[2], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[2]) % 4) % 4),
            'base64'
        );
        payload_text := pg_catalog.convert_from(payload_bytes, 'UTF8');
        fields := pg_catalog.string_to_array(payload_text, '|');
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END;

    IF pg_catalog.cardinality(fields) <> 19
       OR fields[1] <> 'v1'
       OR fields[2] IS NULL
       OR fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[4] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[5] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[6] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[7] !~ '^[a-z][a-z0-9_]{0,62}$'
       OR fields[8] !~ '^[a-z][a-z0-9_]{0,31}$'
       OR fields[9] NOT IN ('student', 'actor', 'service', 'system_operation')
       OR fields[10] IS NULL
       OR fields[11] IS NULL
       OR fields[12] IS NULL
       OR fields[13] IS NULL
       OR fields[14] IS NULL
       OR fields[17] !~ '^[A-Za-z0-9_-]{16,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context claims' USING ERRCODE = '28000';
    END IF;

    IF fields[2] !~ '^[A-Za-z0-9._-]{1,64}$'
       OR fields[10] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[11] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[13] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[14] !~ '^[A-Za-z0-9._:-]{0,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context identity claim' USING ERRCODE = '28000';
    END IF;

    IF fields[5] <> expected_audience
       OR fields[6] <> expected_schema
       OR fields[7] <> expected_resource
       OR fields[8] <> expected_action
       OR fields[9] <> expected_context_type THEN
        RAISE EXCEPTION 'RLS context scope mismatch' USING ERRCODE = '28000';
    END IF;

    IF (session_identity = 'auth_runtime' AND fields[4] <> 'auth-service')
       OR (session_identity = 'user_runtime' AND fields[4] <> 'user-service')
       OR (session_identity = 'lessons_runtime' AND fields[4] <> 'lessons-service')
       OR (session_identity = 'user_system' AND fields[4] <> 'user-system')
       OR (session_identity = 'lessons_system' AND fields[4] <> 'lessons-system')
       OR session_identity NOT IN (
           'auth_runtime', 'user_runtime', 'lessons_runtime',
           'user_system', 'lessons_system'
       ) THEN
        RAISE EXCEPTION 'RLS context caller does not match database identity' USING ERRCODE = '28000';
    END IF;

    IF (fields[9] = 'student' AND (fields[3] <> 'user' OR fields[10] = ''))
       OR (fields[9] = 'actor' AND
           (fields[3] <> 'auth' OR fields[11] = '' OR fields[12] !~ '^[1-9][0-9]*$'))
       OR (fields[9] = 'system_operation' AND
           (fields[3] <> 'platform' OR fields[10] = ''))
       OR (fields[9] = 'service' AND fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')) THEN
        RAISE EXCEPTION 'RLS context issuer/type mismatch' USING ERRCODE = '28000';
    END IF;

    IF fields[12] <> '' AND fields[12] !~ '^[0-9]+$' THEN
        RAISE EXCEPTION 'invalid RLS authorization revision' USING ERRCODE = '28000';
    END IF;
    authorization_revision := CASE WHEN fields[12] = '' THEN 0 ELSE fields[12]::bigint END;

    BEGIN
        token_txid := fields[15]::bigint;
        token_backend := fields[16]::integer;
        issued_epoch := fields[18]::bigint;
        expires_epoch := fields[19]::bigint;
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context numeric claim' USING ERRCODE = '28000';
    END;

    IF token_txid <= 0
       OR token_backend <= 0
       OR token_txid <> pg_catalog.txid_current()
       OR token_backend <> pg_catalog.pg_backend_pid() THEN
        RAISE EXCEPTION 'RLS context transaction binding mismatch' USING ERRCODE = '28000';
    END IF;

    current_epoch := pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.clock_timestamp()))::bigint;
    IF issued_epoch <= 0
       OR expires_epoch <= issued_epoch
       OR expires_epoch - issued_epoch > 300
       OR issued_epoch > current_epoch + 30
       OR expires_epoch <= current_epoch THEN
        RAISE EXCEPTION 'RLS context is outside its validity window' USING ERRCODE = '28000';
    END IF;

    SELECT *
      INTO context_key
      FROM platform.security_context_keys
     WHERE key_id = fields[2]
       AND revoked_at IS NULL
       AND valid_from <= pg_catalog.clock_timestamp()
       AND (valid_until IS NULL OR valid_until > pg_catalog.clock_timestamp());

    IF NOT FOUND THEN
        RAISE EXCEPTION 'RLS context signing key is not active' USING ERRCODE = '28000';
    END IF;

    expected_signature := platform.hmac(payload_bytes, context_key.key_material, 'sha256');
    IF pg_catalog.octet_length(signature_bytes) <> 32
       OR NOT platform.secure_bytea_equal(expected_signature, signature_bytes) THEN
        RAISE EXCEPTION 'RLS context signature is invalid' USING ERRCODE = '28000';
    END IF;

    IF fields[9] = 'system_operation' THEN
        SELECT EXISTS (
            SELECT 1
              FROM platform.security_context_system_operations operation
             WHERE operation.operation_code = fields[10]
               AND operation.caller = fields[4]
               AND operation.audience = fields[5]
               AND operation.schema_name = fields[6]
               AND operation.resource = fields[7]
               AND operation.action = fields[8]
               AND operation.valid_from <= pg_catalog.clock_timestamp()
               AND (operation.valid_until IS NULL OR operation.valid_until > pg_catalog.clock_timestamp())
        ) INTO operation_exists;
        IF NOT operation_exists THEN
            RAISE EXCEPTION 'RLS system operation is not registered' USING ERRCODE = '28000';
        END IF;
    END IF;

    RETURN pg_catalog.jsonb_build_object(
        'format_version', fields[1],
        'key_id', fields[2],
        'issuer', fields[3],
        'caller', fields[4],
        'audience', fields[5],
        'schema', fields[6],
        'resource', fields[7],
        'action', fields[8],
        'context_type', fields[9],
        'subject_id', fields[10],
        'actor_staff_id', fields[11],
        'authorization_revision', authorization_revision,
        'request_id', fields[13],
        'correlation_id', fields[14],
        'transaction_id', token_txid,
        'backend_pid', token_backend,
        'nonce', fields[17],
        'issued_at', pg_catalog.to_timestamp(issued_epoch),
        'expires_at', pg_catalog.to_timestamp(expires_epoch)
    );
END
$function$;
ALTER FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.current_rls_context(
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    context_token text;
BEGIN
    context_token := pg_catalog.current_setting('app.rls_context', true);
    IF context_token IS NULL OR context_token = '' THEN
        RAISE EXCEPTION 'signed RLS context is required' USING ERRCODE = '28000';
    END IF;

    RETURN platform.verify_rls_context(
        context_token,
        expected_audience,
        expected_schema,
        expected_resource,
        expected_action,
        expected_context_type
    );
END
$function$;
ALTER FUNCTION platform.current_rls_context(text, text, text, text, text)
    OWNER TO platform_owner;

CREATE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    previous_valid_until timestamptz DEFAULT NULL
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    existing_key bytea;
    existing_revoked timestamptz;
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may provision keys' USING ERRCODE = '42501';
    END IF;
    IF requested_key_id IS NULL
       OR requested_key_id !~ '^[A-Za-z0-9._-]{1,64}$'
       OR requested_key_material IS NULL
       OR pg_catalog.octet_length(requested_key_material) <> 32 THEN
        RAISE EXCEPTION 'invalid Platform context key material';
    END IF;
    IF previous_valid_until IS NOT NULL
       AND (previous_valid_until <= pg_catalog.clock_timestamp()
            OR previous_valid_until > pg_catalog.clock_timestamp() + interval '15 minutes') THEN
        RAISE EXCEPTION 'previous key overlap must be within fifteen minutes';
    END IF;

    SELECT key_material, revoked_at
      INTO existing_key, existing_revoked
      FROM platform.security_context_keys
     WHERE key_id = requested_key_id;
    IF FOUND THEN
        IF existing_revoked IS NOT NULL
           OR NOT platform.secure_bytea_equal(existing_key, requested_key_material) THEN
            RAISE EXCEPTION 'Platform context key ID is already bound to different material';
        END IF;
        RETURN false;
    END IF;

    IF previous_valid_until IS NULL THEN
        UPDATE platform.security_context_keys
           SET valid_until = pg_catalog.clock_timestamp()
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    ELSE
        UPDATE platform.security_context_keys
           SET valid_until = previous_valid_until
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    END IF;

    INSERT INTO platform.security_context_keys(key_id, key_material)
    VALUES (requested_key_id, requested_key_material);
    RETURN true;
END
$function$;
ALTER FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.revoke_security_context_key(requested_key_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may revoke keys' USING ERRCODE = '42501';
    END IF;
    UPDATE platform.security_context_keys
       SET revoked_at = pg_catalog.clock_timestamp(),
           valid_until = pg_catalog.clock_timestamp()
     WHERE key_id = requested_key_id
       AND revoked_at IS NULL;
    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.revoke_security_context_key(text)
    OWNER TO platform_context_verifier;

CREATE TABLE platform.audit_events (
    source_service text NOT NULL,
    event_id uuid NOT NULL,
    schema_version integer NOT NULL,
    actor_type text NOT NULL,
    actor_id text,
    request_id text,
    correlation_id text,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (source_service, event_id),
    CONSTRAINT platform_audit_source CHECK (source_service IN ('auth', 'user', 'lessons', 'platform')),
    CONSTRAINT platform_audit_schema_version CHECK (schema_version > 0),
    CONSTRAINT platform_audit_actor_type CHECK (actor_type IN ('staff', 'student', 'service', 'system')),
    CONSTRAINT platform_audit_action_length CHECK (pg_catalog.length(action) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_entity_type_length CHECK (pg_catalog.length(entity_type) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_details_size CHECK (pg_catalog.pg_column_size(details) <= 16384)
);
ALTER TABLE platform.audit_events OWNER TO platform_audit_writer;
CREATE INDEX platform_audit_actor_time_idx
    ON platform.audit_events (actor_type, actor_id, recorded_at DESC);
CREATE INDEX platform_audit_entity_time_idx
    ON platform.audit_events (entity_type, entity_id, recorded_at DESC);
CREATE INDEX platform_audit_action_time_idx
    ON platform.audit_events (action, recorded_at DESC);

CREATE FUNCTION platform.reject_audit_mutation()
RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    RAISE EXCEPTION 'Platform audit ledger is append-only' USING ERRCODE = '55000';
END
$function$;
ALTER FUNCTION platform.reject_audit_mutation() OWNER TO platform_audit_writer;

CREATE TRIGGER platform_audit_no_update_delete
    BEFORE UPDATE OR DELETE ON platform.audit_events
    FOR EACH ROW EXECUTE FUNCTION platform.reject_audit_mutation();
CREATE TRIGGER platform_audit_no_truncate
    BEFORE TRUNCATE ON platform.audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION platform.reject_audit_mutation();

CREATE FUNCTION platform.append_audit_event(
    requested_event_id uuid,
    requested_source_service text,
    requested_schema_version integer,
    requested_actor_type text,
    requested_actor_id text,
    requested_request_id text,
    requested_correlation_id text,
    requested_action text,
    requested_entity_type text,
    requested_entity_id text,
    requested_details jsonb
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_audit_ingestor' THEN
        RAISE EXCEPTION 'only the Platform audit ingestor may append events' USING ERRCODE = '42501';
    END IF;
    IF requested_event_id IS NULL
       OR requested_source_service NOT IN ('auth', 'user', 'lessons', 'platform')
       OR requested_schema_version IS NULL OR requested_schema_version <= 0
       OR requested_actor_type NOT IN ('staff', 'student', 'service', 'system')
       OR requested_action IS NULL OR pg_catalog.length(requested_action) NOT BETWEEN 1 AND 128
       OR requested_entity_type IS NULL OR pg_catalog.length(requested_entity_type) NOT BETWEEN 1 AND 128
       OR requested_details IS NULL
       OR pg_catalog.pg_column_size(requested_details) > 16384 THEN
        RAISE EXCEPTION 'invalid Platform audit event';
    END IF;

    INSERT INTO platform.audit_events(
        source_service, event_id, schema_version, actor_type, actor_id,
        request_id, correlation_id, action, entity_type, entity_id, details
    )
    VALUES (
        requested_source_service, requested_event_id, requested_schema_version,
        requested_actor_type, requested_actor_id, requested_request_id,
        requested_correlation_id, requested_action, requested_entity_type,
        requested_entity_id, requested_details
    )
    ON CONFLICT (source_service, event_id) DO NOTHING;

    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    OWNER TO platform_audit_writer;

-- The runtime roles may only call the verifier; they cannot read keys,
-- modify the system-operation registry, or access the central audit ledger.
REVOKE ALL ON ALL TABLES IN SCHEMA platform FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA platform FROM PUBLIC;

GRANT USAGE ON SCHEMA platform TO auth_runtime, user_runtime, user_system,
    lessons_runtime, lessons_system, platform_key_provisioner, platform_audit_ingestor;
GRANT EXECUTE ON FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.current_rls_context(text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.revoke_security_context_key(text)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    TO platform_audit_ingestor;

REVOKE ALL ON platform.security_context_keys FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.security_context_system_operations FROM PUBLIC, auth_runtime,
    user_runtime, user_system, lessons_runtime, lessons_system,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.audit_events FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
),
    CONSTRAINT security_context_system_operations_action
        CHECK (action ~ '^[a-z][a-z0-9_]{0,31}

CREATE FUNCTION platform.secure_bytea_equal(left_value bytea, right_value bytea)
RETURNS boolean
LANGUAGE plpgsql
IMMUTABLE
STRICT
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    offset_value integer;
    difference integer := 0;
    value_length integer;
BEGIN
    value_length := pg_catalog.octet_length(left_value);
    IF value_length <> pg_catalog.octet_length(right_value) THEN
        RETURN false;
    END IF;

    IF value_length = 0 THEN
        RETURN true;
    END IF;

    FOR offset_value IN 0..value_length - 1 LOOP
        difference := difference |
            (pg_catalog.get_byte(left_value, offset_value) #
             pg_catalog.get_byte(right_value, offset_value));
    END LOOP;

    RETURN difference = 0;
END
$function$;
ALTER FUNCTION platform.secure_bytea_equal(bytea, bytea) OWNER TO platform_context_verifier;

CREATE FUNCTION platform.verify_rls_context(
    context_token text,
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    token_parts text[];
    payload_bytes bytea;
    signature_bytes bytea;
    payload_text text;
    fields text[];
    context_key platform.security_context_keys%ROWTYPE;
    expected_signature bytea;
    issued_epoch bigint;
    expires_epoch bigint;
    current_epoch bigint;
    token_txid bigint;
    token_backend integer;
    authorization_revision bigint;
    operation_exists boolean;
    session_identity text := session_user;
BEGIN
    IF context_token IS NULL OR pg_catalog.length(context_token) > 8192 THEN
        RAISE EXCEPTION 'invalid RLS context token' USING ERRCODE = '28000';
    END IF;

    token_parts := pg_catalog.string_to_array(context_token, '.');
    IF pg_catalog.cardinality(token_parts) <> 2
       OR token_parts[1] = ''
       OR token_parts[2] = '' THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END IF;

    BEGIN
        payload_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[1], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[1]) % 4) % 4),
            'base64'
        );
        signature_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[2], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[2]) % 4) % 4),
            'base64'
        );
        payload_text := pg_catalog.convert_from(payload_bytes, 'UTF8');
        fields := pg_catalog.string_to_array(payload_text, '|');
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END;

    IF pg_catalog.cardinality(fields) <> 19
       OR fields[1] <> 'v1'
       OR fields[2] IS NULL
       OR fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[4] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[5] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[6] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[7] !~ '^[a-z][a-z0-9_]{0,62}$'
       OR fields[8] !~ '^[a-z][a-z0-9_]{0,31}$'
       OR fields[9] NOT IN ('student', 'actor', 'service', 'system_operation')
       OR fields[10] IS NULL
       OR fields[11] IS NULL
       OR fields[12] IS NULL
       OR fields[13] IS NULL
       OR fields[14] IS NULL
       OR fields[17] !~ '^[A-Za-z0-9_-]{16,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context claims' USING ERRCODE = '28000';
    END IF;

    IF fields[2] !~ '^[A-Za-z0-9._-]{1,64}$'
       OR fields[10] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[11] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[13] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[14] !~ '^[A-Za-z0-9._:-]{0,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context identity claim' USING ERRCODE = '28000';
    END IF;

    IF fields[5] <> expected_audience
       OR fields[6] <> expected_schema
       OR fields[7] <> expected_resource
       OR fields[8] <> expected_action
       OR fields[9] <> expected_context_type THEN
        RAISE EXCEPTION 'RLS context scope mismatch' USING ERRCODE = '28000';
    END IF;

    IF (session_identity = 'auth_runtime' AND fields[4] <> 'auth-service')
       OR (session_identity = 'user_runtime' AND fields[4] <> 'user-service')
       OR (session_identity = 'lessons_runtime' AND fields[4] <> 'lessons-service')
       OR (session_identity = 'user_system' AND fields[4] <> 'user-system')
       OR (session_identity = 'lessons_system' AND fields[4] <> 'lessons-system')
       OR session_identity NOT IN (
           'auth_runtime', 'user_runtime', 'lessons_runtime',
           'user_system', 'lessons_system'
       ) THEN
        RAISE EXCEPTION 'RLS context caller does not match database identity' USING ERRCODE = '28000';
    END IF;

    IF (fields[9] = 'student' AND (fields[3] <> 'user' OR fields[10] = ''))
       OR (fields[9] = 'actor' AND
           (fields[3] <> 'auth' OR fields[11] = '' OR fields[12] !~ '^[1-9][0-9]*$'))
       OR (fields[9] = 'system_operation' AND
           (fields[3] <> 'platform' OR fields[10] = ''))
       OR (fields[9] = 'service' AND fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')) THEN
        RAISE EXCEPTION 'RLS context issuer/type mismatch' USING ERRCODE = '28000';
    END IF;

    IF fields[12] <> '' AND fields[12] !~ '^[0-9]+$' THEN
        RAISE EXCEPTION 'invalid RLS authorization revision' USING ERRCODE = '28000';
    END IF;
    authorization_revision := CASE WHEN fields[12] = '' THEN 0 ELSE fields[12]::bigint END;

    BEGIN
        token_txid := fields[15]::bigint;
        token_backend := fields[16]::integer;
        issued_epoch := fields[18]::bigint;
        expires_epoch := fields[19]::bigint;
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context numeric claim' USING ERRCODE = '28000';
    END;

    IF token_txid <= 0
       OR token_backend <= 0
       OR token_txid <> pg_catalog.txid_current()
       OR token_backend <> pg_catalog.pg_backend_pid() THEN
        RAISE EXCEPTION 'RLS context transaction binding mismatch' USING ERRCODE = '28000';
    END IF;

    current_epoch := pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.clock_timestamp()))::bigint;
    IF issued_epoch <= 0
       OR expires_epoch <= issued_epoch
       OR expires_epoch - issued_epoch > 300
       OR issued_epoch > current_epoch + 30
       OR expires_epoch <= current_epoch THEN
        RAISE EXCEPTION 'RLS context is outside its validity window' USING ERRCODE = '28000';
    END IF;

    SELECT *
      INTO context_key
      FROM platform.security_context_keys
     WHERE key_id = fields[2]
       AND revoked_at IS NULL
       AND valid_from <= pg_catalog.clock_timestamp()
       AND (valid_until IS NULL OR valid_until > pg_catalog.clock_timestamp());

    IF NOT FOUND THEN
        RAISE EXCEPTION 'RLS context signing key is not active' USING ERRCODE = '28000';
    END IF;

    expected_signature := platform.hmac(payload_bytes, context_key.key_material, 'sha256');
    IF pg_catalog.octet_length(signature_bytes) <> 32
       OR NOT platform.secure_bytea_equal(expected_signature, signature_bytes) THEN
        RAISE EXCEPTION 'RLS context signature is invalid' USING ERRCODE = '28000';
    END IF;

    IF fields[9] = 'system_operation' THEN
        SELECT EXISTS (
            SELECT 1
              FROM platform.security_context_system_operations operation
             WHERE operation.operation_code = fields[10]
               AND operation.caller = fields[4]
               AND operation.audience = fields[5]
               AND operation.schema_name = fields[6]
               AND operation.resource = fields[7]
               AND operation.action = fields[8]
               AND operation.valid_from <= pg_catalog.clock_timestamp()
               AND (operation.valid_until IS NULL OR operation.valid_until > pg_catalog.clock_timestamp())
        ) INTO operation_exists;
        IF NOT operation_exists THEN
            RAISE EXCEPTION 'RLS system operation is not registered' USING ERRCODE = '28000';
        END IF;
    END IF;

    RETURN pg_catalog.jsonb_build_object(
        'format_version', fields[1],
        'key_id', fields[2],
        'issuer', fields[3],
        'caller', fields[4],
        'audience', fields[5],
        'schema', fields[6],
        'resource', fields[7],
        'action', fields[8],
        'context_type', fields[9],
        'subject_id', fields[10],
        'actor_staff_id', fields[11],
        'authorization_revision', authorization_revision,
        'request_id', fields[13],
        'correlation_id', fields[14],
        'transaction_id', token_txid,
        'backend_pid', token_backend,
        'nonce', fields[17],
        'issued_at', pg_catalog.to_timestamp(issued_epoch),
        'expires_at', pg_catalog.to_timestamp(expires_epoch)
    );
END
$function$;
ALTER FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.current_rls_context(
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    context_token text;
BEGIN
    context_token := pg_catalog.current_setting('app.rls_context', true);
    IF context_token IS NULL OR context_token = '' THEN
        RAISE EXCEPTION 'signed RLS context is required' USING ERRCODE = '28000';
    END IF;

    RETURN platform.verify_rls_context(
        context_token,
        expected_audience,
        expected_schema,
        expected_resource,
        expected_action,
        expected_context_type
    );
END
$function$;
ALTER FUNCTION platform.current_rls_context(text, text, text, text, text)
    OWNER TO platform_owner;

CREATE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    previous_valid_until timestamptz DEFAULT NULL
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    existing_key bytea;
    existing_revoked timestamptz;
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may provision keys' USING ERRCODE = '42501';
    END IF;
    IF requested_key_id IS NULL
       OR requested_key_id !~ '^[A-Za-z0-9._-]{1,64}$'
       OR requested_key_material IS NULL
       OR pg_catalog.octet_length(requested_key_material) <> 32 THEN
        RAISE EXCEPTION 'invalid Platform context key material';
    END IF;
    IF previous_valid_until IS NOT NULL
       AND (previous_valid_until <= pg_catalog.clock_timestamp()
            OR previous_valid_until > pg_catalog.clock_timestamp() + interval '15 minutes') THEN
        RAISE EXCEPTION 'previous key overlap must be within fifteen minutes';
    END IF;

    SELECT key_material, revoked_at
      INTO existing_key, existing_revoked
      FROM platform.security_context_keys
     WHERE key_id = requested_key_id;
    IF FOUND THEN
        IF existing_revoked IS NOT NULL
           OR NOT platform.secure_bytea_equal(existing_key, requested_key_material) THEN
            RAISE EXCEPTION 'Platform context key ID is already bound to different material';
        END IF;
        RETURN false;
    END IF;

    IF previous_valid_until IS NULL THEN
        UPDATE platform.security_context_keys
           SET valid_until = pg_catalog.clock_timestamp()
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    ELSE
        UPDATE platform.security_context_keys
           SET valid_until = previous_valid_until
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    END IF;

    INSERT INTO platform.security_context_keys(key_id, key_material)
    VALUES (requested_key_id, requested_key_material);
    RETURN true;
END
$function$;
ALTER FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.revoke_security_context_key(requested_key_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may revoke keys' USING ERRCODE = '42501';
    END IF;
    UPDATE platform.security_context_keys
       SET revoked_at = pg_catalog.clock_timestamp(),
           valid_until = pg_catalog.clock_timestamp()
     WHERE key_id = requested_key_id
       AND revoked_at IS NULL;
    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.revoke_security_context_key(text)
    OWNER TO platform_context_verifier;

CREATE TABLE platform.audit_events (
    source_service text NOT NULL,
    event_id uuid NOT NULL,
    schema_version integer NOT NULL,
    actor_type text NOT NULL,
    actor_id text,
    request_id text,
    correlation_id text,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (source_service, event_id),
    CONSTRAINT platform_audit_source CHECK (source_service IN ('auth', 'user', 'lessons', 'platform')),
    CONSTRAINT platform_audit_schema_version CHECK (schema_version > 0),
    CONSTRAINT platform_audit_actor_type CHECK (actor_type IN ('staff', 'student', 'service', 'system')),
    CONSTRAINT platform_audit_action_length CHECK (pg_catalog.length(action) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_entity_type_length CHECK (pg_catalog.length(entity_type) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_details_size CHECK (pg_catalog.pg_column_size(details) <= 16384)
);
ALTER TABLE platform.audit_events OWNER TO platform_audit_writer;
CREATE INDEX platform_audit_actor_time_idx
    ON platform.audit_events (actor_type, actor_id, recorded_at DESC);
CREATE INDEX platform_audit_entity_time_idx
    ON platform.audit_events (entity_type, entity_id, recorded_at DESC);
CREATE INDEX platform_audit_action_time_idx
    ON platform.audit_events (action, recorded_at DESC);

CREATE FUNCTION platform.reject_audit_mutation()
RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    RAISE EXCEPTION 'Platform audit ledger is append-only' USING ERRCODE = '55000';
END
$function$;
ALTER FUNCTION platform.reject_audit_mutation() OWNER TO platform_audit_writer;

CREATE TRIGGER platform_audit_no_update_delete
    BEFORE UPDATE OR DELETE ON platform.audit_events
    FOR EACH ROW EXECUTE FUNCTION platform.reject_audit_mutation();
CREATE TRIGGER platform_audit_no_truncate
    BEFORE TRUNCATE ON platform.audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION platform.reject_audit_mutation();

CREATE FUNCTION platform.append_audit_event(
    requested_event_id uuid,
    requested_source_service text,
    requested_schema_version integer,
    requested_actor_type text,
    requested_actor_id text,
    requested_request_id text,
    requested_correlation_id text,
    requested_action text,
    requested_entity_type text,
    requested_entity_id text,
    requested_details jsonb
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_audit_ingestor' THEN
        RAISE EXCEPTION 'only the Platform audit ingestor may append events' USING ERRCODE = '42501';
    END IF;
    IF requested_event_id IS NULL
       OR requested_source_service NOT IN ('auth', 'user', 'lessons', 'platform')
       OR requested_schema_version IS NULL OR requested_schema_version <= 0
       OR requested_actor_type NOT IN ('staff', 'student', 'service', 'system')
       OR requested_action IS NULL OR pg_catalog.length(requested_action) NOT BETWEEN 1 AND 128
       OR requested_entity_type IS NULL OR pg_catalog.length(requested_entity_type) NOT BETWEEN 1 AND 128
       OR requested_details IS NULL
       OR pg_catalog.pg_column_size(requested_details) > 16384 THEN
        RAISE EXCEPTION 'invalid Platform audit event';
    END IF;

    INSERT INTO platform.audit_events(
        source_service, event_id, schema_version, actor_type, actor_id,
        request_id, correlation_id, action, entity_type, entity_id, details
    )
    VALUES (
        requested_source_service, requested_event_id, requested_schema_version,
        requested_actor_type, requested_actor_id, requested_request_id,
        requested_correlation_id, requested_action, requested_entity_type,
        requested_entity_id, requested_details
    )
    ON CONFLICT (source_service, event_id) DO NOTHING;

    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    OWNER TO platform_audit_writer;

-- The runtime roles may only call the verifier; they cannot read keys,
-- modify the system-operation registry, or access the central audit ledger.
REVOKE ALL ON ALL TABLES IN SCHEMA platform FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA platform FROM PUBLIC;

GRANT USAGE ON SCHEMA platform TO auth_runtime, user_runtime, user_system,
    lessons_runtime, lessons_system, platform_key_provisioner, platform_audit_ingestor;
GRANT EXECUTE ON FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.current_rls_context(text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.revoke_security_context_key(text)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    TO platform_audit_ingestor;

REVOKE ALL ON platform.security_context_keys FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.security_context_system_operations FROM PUBLIC, auth_runtime,
    user_runtime, user_system, lessons_runtime, lessons_system,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.audit_events FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
),
    CONSTRAINT security_context_system_operations_validity
        CHECK (valid_until IS NULL OR valid_until > valid_from)
);
CREATE INDEX security_context_system_operations_scope_idx
    ON platform.security_context_system_operations
       (caller, audience, schema_name, resource, action, operation_code);
GRANT INSERT ON platform.security_context_system_operations TO tele_arch_migrator;
GRANT EXECUTE ON FUNCTION platform.hmac(bytea, bytea, text) TO platform_context_verifier;

CREATE FUNCTION platform.secure_bytea_equal(left_value bytea, right_value bytea)
RETURNS boolean
LANGUAGE plpgsql
IMMUTABLE
STRICT
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    offset_value integer;
    difference integer := 0;
    value_length integer;
BEGIN
    value_length := pg_catalog.octet_length(left_value);
    IF value_length <> pg_catalog.octet_length(right_value) THEN
        RETURN false;
    END IF;

    IF value_length = 0 THEN
        RETURN true;
    END IF;

    FOR offset_value IN 0..value_length - 1 LOOP
        difference := difference |
            (pg_catalog.get_byte(left_value, offset_value) #
             pg_catalog.get_byte(right_value, offset_value));
    END LOOP;

    RETURN difference = 0;
END
$function$;
ALTER FUNCTION platform.secure_bytea_equal(bytea, bytea) OWNER TO platform_context_verifier;

CREATE FUNCTION platform.verify_rls_context(
    context_token text,
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    token_parts text[];
    payload_bytes bytea;
    signature_bytes bytea;
    payload_text text;
    fields text[];
    context_key platform.security_context_keys%ROWTYPE;
    expected_signature bytea;
    issued_epoch bigint;
    expires_epoch bigint;
    current_epoch bigint;
    token_txid bigint;
    token_backend integer;
    authorization_revision bigint;
    operation_exists boolean;
    session_identity text := session_user;
BEGIN
    IF context_token IS NULL OR pg_catalog.length(context_token) > 8192 THEN
        RAISE EXCEPTION 'invalid RLS context token' USING ERRCODE = '28000';
    END IF;

    token_parts := pg_catalog.string_to_array(context_token, '.');
    IF pg_catalog.cardinality(token_parts) <> 2
       OR token_parts[1] = ''
       OR token_parts[2] = '' THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END IF;

    BEGIN
        payload_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[1], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[1]) % 4) % 4),
            'base64'
        );
        signature_bytes := pg_catalog.decode(
            pg_catalog.translate(token_parts[2], '-_', '+/') ||
            pg_catalog.repeat('=', (4 - pg_catalog.length(token_parts[2]) % 4) % 4),
            'base64'
        );
        payload_text := pg_catalog.convert_from(payload_bytes, 'UTF8');
        fields := pg_catalog.string_to_array(payload_text, '|');
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context token encoding' USING ERRCODE = '28000';
    END;

    IF pg_catalog.cardinality(fields) <> 19
       OR fields[1] <> 'v1'
       OR fields[2] IS NULL
       OR fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[4] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[5] !~ '^[a-z][a-z0-9_-]{0,62}$'
       OR fields[6] NOT IN ('auth', 'user', 'lessons', 'platform')
       OR fields[7] !~ '^[a-z][a-z0-9_]{0,62}$'
       OR fields[8] !~ '^[a-z][a-z0-9_]{0,31}$'
       OR fields[9] NOT IN ('student', 'actor', 'service', 'system_operation')
       OR fields[10] IS NULL
       OR fields[11] IS NULL
       OR fields[12] IS NULL
       OR fields[13] IS NULL
       OR fields[14] IS NULL
       OR fields[17] !~ '^[A-Za-z0-9_-]{16,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context claims' USING ERRCODE = '28000';
    END IF;

    IF fields[2] !~ '^[A-Za-z0-9._-]{1,64}$'
       OR fields[10] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[11] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[13] !~ '^[A-Za-z0-9._:-]{0,128}$'
       OR fields[14] !~ '^[A-Za-z0-9._:-]{0,128}$' THEN
        RAISE EXCEPTION 'invalid RLS context identity claim' USING ERRCODE = '28000';
    END IF;

    IF fields[5] <> expected_audience
       OR fields[6] <> expected_schema
       OR fields[7] <> expected_resource
       OR fields[8] <> expected_action
       OR fields[9] <> expected_context_type THEN
        RAISE EXCEPTION 'RLS context scope mismatch' USING ERRCODE = '28000';
    END IF;

    IF (session_identity = 'auth_runtime' AND fields[4] <> 'auth-service')
       OR (session_identity = 'user_runtime' AND fields[4] <> 'user-service')
       OR (session_identity = 'lessons_runtime' AND fields[4] <> 'lessons-service')
       OR (session_identity = 'user_system' AND fields[4] <> 'user-system')
       OR (session_identity = 'lessons_system' AND fields[4] <> 'lessons-system')
       OR session_identity NOT IN (
           'auth_runtime', 'user_runtime', 'lessons_runtime',
           'user_system', 'lessons_system'
       ) THEN
        RAISE EXCEPTION 'RLS context caller does not match database identity' USING ERRCODE = '28000';
    END IF;

    IF (fields[9] = 'student' AND (fields[3] <> 'user' OR fields[10] = ''))
       OR (fields[9] = 'actor' AND
           (fields[3] <> 'auth' OR fields[11] = '' OR fields[12] !~ '^[1-9][0-9]*$'))
       OR (fields[9] = 'system_operation' AND
           (fields[3] <> 'platform' OR fields[10] = ''))
       OR (fields[9] = 'service' AND fields[3] NOT IN ('auth', 'user', 'lessons', 'platform')) THEN
        RAISE EXCEPTION 'RLS context issuer/type mismatch' USING ERRCODE = '28000';
    END IF;

    IF fields[12] <> '' AND fields[12] !~ '^[0-9]+$' THEN
        RAISE EXCEPTION 'invalid RLS authorization revision' USING ERRCODE = '28000';
    END IF;
    authorization_revision := CASE WHEN fields[12] = '' THEN 0 ELSE fields[12]::bigint END;

    BEGIN
        token_txid := fields[15]::bigint;
        token_backend := fields[16]::integer;
        issued_epoch := fields[18]::bigint;
        expires_epoch := fields[19]::bigint;
    EXCEPTION WHEN OTHERS THEN
        RAISE EXCEPTION 'invalid RLS context numeric claim' USING ERRCODE = '28000';
    END;

    IF token_txid <= 0
       OR token_backend <= 0
       OR token_txid <> pg_catalog.txid_current()
       OR token_backend <> pg_catalog.pg_backend_pid() THEN
        RAISE EXCEPTION 'RLS context transaction binding mismatch' USING ERRCODE = '28000';
    END IF;

    current_epoch := pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.clock_timestamp()))::bigint;
    IF issued_epoch <= 0
       OR expires_epoch <= issued_epoch
       OR expires_epoch - issued_epoch > 300
       OR issued_epoch > current_epoch + 30
       OR expires_epoch <= current_epoch THEN
        RAISE EXCEPTION 'RLS context is outside its validity window' USING ERRCODE = '28000';
    END IF;

    SELECT *
      INTO context_key
      FROM platform.security_context_keys
     WHERE key_id = fields[2]
       AND revoked_at IS NULL
       AND valid_from <= pg_catalog.clock_timestamp()
       AND (valid_until IS NULL OR valid_until > pg_catalog.clock_timestamp());

    IF NOT FOUND THEN
        RAISE EXCEPTION 'RLS context signing key is not active' USING ERRCODE = '28000';
    END IF;

    expected_signature := platform.hmac(payload_bytes, context_key.key_material, 'sha256');
    IF pg_catalog.octet_length(signature_bytes) <> 32
       OR NOT platform.secure_bytea_equal(expected_signature, signature_bytes) THEN
        RAISE EXCEPTION 'RLS context signature is invalid' USING ERRCODE = '28000';
    END IF;

    IF fields[9] = 'system_operation' THEN
        SELECT EXISTS (
            SELECT 1
              FROM platform.security_context_system_operations operation
             WHERE operation.operation_code = fields[10]
               AND operation.caller = fields[4]
               AND operation.audience = fields[5]
               AND operation.schema_name = fields[6]
               AND operation.resource = fields[7]
               AND operation.action = fields[8]
               AND operation.valid_from <= pg_catalog.clock_timestamp()
               AND (operation.valid_until IS NULL OR operation.valid_until > pg_catalog.clock_timestamp())
        ) INTO operation_exists;
        IF NOT operation_exists THEN
            RAISE EXCEPTION 'RLS system operation is not registered' USING ERRCODE = '28000';
        END IF;
    END IF;

    RETURN pg_catalog.jsonb_build_object(
        'format_version', fields[1],
        'key_id', fields[2],
        'issuer', fields[3],
        'caller', fields[4],
        'audience', fields[5],
        'schema', fields[6],
        'resource', fields[7],
        'action', fields[8],
        'context_type', fields[9],
        'subject_id', fields[10],
        'actor_staff_id', fields[11],
        'authorization_revision', authorization_revision,
        'request_id', fields[13],
        'correlation_id', fields[14],
        'transaction_id', token_txid,
        'backend_pid', token_backend,
        'nonce', fields[17],
        'issued_at', pg_catalog.to_timestamp(issued_epoch),
        'expires_at', pg_catalog.to_timestamp(expires_epoch)
    );
END
$function$;
ALTER FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.current_rls_context(
    expected_audience text,
    expected_schema text,
    expected_resource text,
    expected_action text,
    expected_context_type text
)
RETURNS jsonb
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    context_token text;
BEGIN
    context_token := pg_catalog.current_setting('app.rls_context', true);
    IF context_token IS NULL OR context_token = '' THEN
        RAISE EXCEPTION 'signed RLS context is required' USING ERRCODE = '28000';
    END IF;

    RETURN platform.verify_rls_context(
        context_token,
        expected_audience,
        expected_schema,
        expected_resource,
        expected_action,
        expected_context_type
    );
END
$function$;
ALTER FUNCTION platform.current_rls_context(text, text, text, text, text)
    OWNER TO platform_owner;

CREATE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    previous_valid_until timestamptz DEFAULT NULL
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    existing_key bytea;
    existing_revoked timestamptz;
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may provision keys' USING ERRCODE = '42501';
    END IF;
    IF requested_key_id IS NULL
       OR requested_key_id !~ '^[A-Za-z0-9._-]{1,64}$'
       OR requested_key_material IS NULL
       OR pg_catalog.octet_length(requested_key_material) <> 32 THEN
        RAISE EXCEPTION 'invalid Platform context key material';
    END IF;
    IF previous_valid_until IS NOT NULL
       AND (previous_valid_until <= pg_catalog.clock_timestamp()
            OR previous_valid_until > pg_catalog.clock_timestamp() + interval '15 minutes') THEN
        RAISE EXCEPTION 'previous key overlap must be within fifteen minutes';
    END IF;

    SELECT key_material, revoked_at
      INTO existing_key, existing_revoked
      FROM platform.security_context_keys
     WHERE key_id = requested_key_id;
    IF FOUND THEN
        IF existing_revoked IS NOT NULL
           OR NOT platform.secure_bytea_equal(existing_key, requested_key_material) THEN
            RAISE EXCEPTION 'Platform context key ID is already bound to different material';
        END IF;
        RETURN false;
    END IF;

    IF previous_valid_until IS NULL THEN
        UPDATE platform.security_context_keys
           SET valid_until = pg_catalog.clock_timestamp()
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    ELSE
        UPDATE platform.security_context_keys
           SET valid_until = previous_valid_until
         WHERE revoked_at IS NULL AND valid_until IS NULL;
    END IF;

    INSERT INTO platform.security_context_keys(key_id, key_material)
    VALUES (requested_key_id, requested_key_material);
    RETURN true;
END
$function$;
ALTER FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    OWNER TO platform_context_verifier;

CREATE FUNCTION platform.revoke_security_context_key(requested_key_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may revoke keys' USING ERRCODE = '42501';
    END IF;
    UPDATE platform.security_context_keys
       SET revoked_at = pg_catalog.clock_timestamp(),
           valid_until = pg_catalog.clock_timestamp()
     WHERE key_id = requested_key_id
       AND revoked_at IS NULL;
    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.revoke_security_context_key(text)
    OWNER TO platform_context_verifier;

CREATE TABLE platform.audit_events (
    source_service text NOT NULL,
    event_id uuid NOT NULL,
    schema_version integer NOT NULL,
    actor_type text NOT NULL,
    actor_id text,
    request_id text,
    correlation_id text,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (source_service, event_id),
    CONSTRAINT platform_audit_source CHECK (source_service IN ('auth', 'user', 'lessons', 'platform')),
    CONSTRAINT platform_audit_schema_version CHECK (schema_version > 0),
    CONSTRAINT platform_audit_actor_type CHECK (actor_type IN ('staff', 'student', 'service', 'system')),
    CONSTRAINT platform_audit_action_length CHECK (pg_catalog.length(action) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_entity_type_length CHECK (pg_catalog.length(entity_type) BETWEEN 1 AND 128),
    CONSTRAINT platform_audit_details_size CHECK (pg_catalog.pg_column_size(details) <= 16384)
);
ALTER TABLE platform.audit_events OWNER TO platform_audit_writer;
CREATE INDEX platform_audit_actor_time_idx
    ON platform.audit_events (actor_type, actor_id, recorded_at DESC);
CREATE INDEX platform_audit_entity_time_idx
    ON platform.audit_events (entity_type, entity_id, recorded_at DESC);
CREATE INDEX platform_audit_action_time_idx
    ON platform.audit_events (action, recorded_at DESC);

CREATE FUNCTION platform.reject_audit_mutation()
RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    RAISE EXCEPTION 'Platform audit ledger is append-only' USING ERRCODE = '55000';
END
$function$;
ALTER FUNCTION platform.reject_audit_mutation() OWNER TO platform_audit_writer;

CREATE TRIGGER platform_audit_no_update_delete
    BEFORE UPDATE OR DELETE ON platform.audit_events
    FOR EACH ROW EXECUTE FUNCTION platform.reject_audit_mutation();
CREATE TRIGGER platform_audit_no_truncate
    BEFORE TRUNCATE ON platform.audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION platform.reject_audit_mutation();

CREATE FUNCTION platform.append_audit_event(
    requested_event_id uuid,
    requested_source_service text,
    requested_schema_version integer,
    requested_actor_type text,
    requested_actor_id text,
    requested_request_id text,
    requested_correlation_id text,
    requested_action text,
    requested_entity_type text,
    requested_entity_id text,
    requested_details jsonb
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    IF session_user <> 'platform_audit_ingestor' THEN
        RAISE EXCEPTION 'only the Platform audit ingestor may append events' USING ERRCODE = '42501';
    END IF;
    IF requested_event_id IS NULL
       OR requested_source_service NOT IN ('auth', 'user', 'lessons', 'platform')
       OR requested_schema_version IS NULL OR requested_schema_version <= 0
       OR requested_actor_type NOT IN ('staff', 'student', 'service', 'system')
       OR requested_action IS NULL OR pg_catalog.length(requested_action) NOT BETWEEN 1 AND 128
       OR requested_entity_type IS NULL OR pg_catalog.length(requested_entity_type) NOT BETWEEN 1 AND 128
       OR requested_details IS NULL
       OR pg_catalog.pg_column_size(requested_details) > 16384 THEN
        RAISE EXCEPTION 'invalid Platform audit event';
    END IF;

    INSERT INTO platform.audit_events(
        source_service, event_id, schema_version, actor_type, actor_id,
        request_id, correlation_id, action, entity_type, entity_id, details
    )
    VALUES (
        requested_source_service, requested_event_id, requested_schema_version,
        requested_actor_type, requested_actor_id, requested_request_id,
        requested_correlation_id, requested_action, requested_entity_type,
        requested_entity_id, requested_details
    )
    ON CONFLICT (source_service, event_id) DO NOTHING;

    RETURN FOUND;
END
$function$;
ALTER FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    OWNER TO platform_audit_writer;

-- The runtime roles may only call the verifier; they cannot read keys,
-- modify the system-operation registry, or access the central audit ledger.
REVOKE ALL ON ALL TABLES IN SCHEMA platform FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA platform FROM PUBLIC;

GRANT USAGE ON SCHEMA platform TO auth_runtime, user_runtime, user_system,
    lessons_runtime, lessons_system, platform_key_provisioner, platform_audit_ingestor;
GRANT EXECUTE ON FUNCTION platform.verify_rls_context(text, text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.current_rls_context(text, text, text, text, text)
    TO auth_runtime, user_runtime, user_system, lessons_runtime, lessons_system;
GRANT EXECUTE ON FUNCTION platform.provision_security_context_key(text, bytea, timestamptz)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.revoke_security_context_key(text)
    TO platform_key_provisioner;
GRANT EXECUTE ON FUNCTION platform.append_audit_event(uuid, text, integer, text, text, text, text, text, text, text, jsonb)
    TO platform_audit_ingestor;

REVOKE ALL ON platform.security_context_keys FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.security_context_system_operations FROM PUBLIC, auth_runtime,
    user_runtime, user_system, lessons_runtime, lessons_system,
    platform_key_provisioner, platform_audit_ingestor;
REVOKE ALL ON platform.audit_events FROM PUBLIC, auth_runtime, user_runtime,
    user_system, lessons_runtime, lessons_system, tele_arch_migrator,
    platform_key_provisioner, platform_audit_ingestor;
