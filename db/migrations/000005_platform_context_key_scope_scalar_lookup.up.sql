-- 000005: read signed-context key material and scope into explicit scalar fields.
-- Keep verification semantics unchanged while avoiding a composite rowtype
-- descriptor for a key table whose schema was extended by migration 000003.
SET LOCAL ROLE platform_owner;
GRANT CREATE ON SCHEMA platform TO platform_context_verifier;
RESET ROLE;
SET LOCAL ROLE platform_context_verifier;

CREATE OR REPLACE FUNCTION platform.verify_rls_context(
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
    context_key_material bytea;
    context_key_allowed_types text[];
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

    IF (session_identity = 'auth_runtime'
            AND (fields[3] <> 'auth' OR fields[4] <> 'auth-service'))
       OR (session_identity = 'user_runtime'
            AND NOT (
                (fields[9] = 'actor' AND fields[3] = 'auth' AND fields[4] = 'auth-service')
                OR
                (fields[9] IN ('student', 'service') AND fields[3] = 'user' AND fields[4] = 'user-service')
                OR
                (fields[9] = 'system_operation' AND fields[3] = 'platform' AND fields[4] = 'user-service')
            ))
       OR (session_identity = 'lessons_runtime'
            AND (fields[3] <> 'lessons' OR fields[4] <> 'lessons-service'))
       OR (session_identity = 'lessons_system' AND fields[4] <> 'lessons-system')
       OR session_identity NOT IN (
           'auth_runtime', 'user_runtime', 'lessons_runtime',
           'lessons_system'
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

    SELECT key_material, allowed_context_types
      INTO context_key_material, context_key_allowed_types
      FROM platform.security_context_keys
     WHERE key_id = fields[2]
       AND revoked_at IS NULL
       AND valid_from <= pg_catalog.clock_timestamp()
       AND (valid_until IS NULL OR valid_until > pg_catalog.clock_timestamp());

    IF NOT FOUND THEN
        RAISE EXCEPTION 'RLS context signing key is not active' USING ERRCODE = '28000';
    END IF;


    IF NOT (fields[9] = ANY(context_key_allowed_types)) THEN
        RAISE EXCEPTION 'RLS context type is not authorized by the signing key' USING ERRCODE = '28000';
    END IF;

    expected_signature := platform.hmac(payload_bytes, context_key_material, 'sha256');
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

RESET ROLE;
SET LOCAL ROLE platform_owner;
REVOKE CREATE ON SCHEMA platform FROM platform_context_verifier;
RESET ROLE;
