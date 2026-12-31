-- 000003: restrict each Platform HMAC key to explicit RLS context types.
-- The legacy User key can no longer mint Auth actor contexts. Auth receives a
-- separately provisioned actor-only key; the database enforces this boundary.
-- platform_context_verifier owns the key table and SECURITY DEFINER
-- verification/provisioning functions. Grant its DDL privilege only for this
-- migration, then restore the least-privilege schema ACL before commit.
SET LOCAL ROLE platform_owner;
GRANT CREATE ON SCHEMA platform TO platform_context_verifier;
RESET ROLE;
SET LOCAL ROLE platform_context_verifier;
ALTER TABLE platform.security_context_keys
    ADD COLUMN allowed_context_types text[] NOT NULL
    DEFAULT ARRAY['student', 'service', 'system_operation']::text[];

ALTER TABLE platform.security_context_keys
    ADD CONSTRAINT security_context_keys_context_types
    CHECK (
        pg_catalog.cardinality(allowed_context_types) > 0
        AND allowed_context_types <@ ARRAY['student', 'actor', 'service', 'system_operation']::text[]
        AND (NOT ('actor' = ANY(allowed_context_types))
             OR allowed_context_types = ARRAY['actor']::text[])
    );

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


    IF NOT (fields[9] = ANY(context_key.allowed_context_types)) THEN
        RAISE EXCEPTION 'RLS context type is not authorized by the signing key' USING ERRCODE = '28000';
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


CREATE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    requested_context_types text[],
    previous_valid_until timestamptz
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
DECLARE
    existing_key bytea;
    existing_revoked timestamptz;
    existing_context_types text[];
BEGIN
    IF session_user <> 'platform_key_provisioner' THEN
        RAISE EXCEPTION 'only the Platform key provisioner may provision keys' USING ERRCODE = '42501';
    END IF;
    IF requested_key_id IS NULL
       OR requested_key_id !~ '^[A-Za-z0-9._-]{1,64}$'
       OR requested_key_material IS NULL
       OR pg_catalog.octet_length(requested_key_material) <> 32
       OR requested_context_types IS NULL
       OR pg_catalog.cardinality(requested_context_types) = 0
       OR NOT (requested_context_types <@ ARRAY['student', 'actor', 'service', 'system_operation']::text[])
       OR ( 'actor' = ANY(requested_context_types)
            AND requested_context_types <> ARRAY['actor']::text[]) THEN
        RAISE EXCEPTION 'invalid Platform context key material or scope';
    END IF;
    IF previous_valid_until IS NOT NULL
       AND (previous_valid_until <= pg_catalog.clock_timestamp()
            OR previous_valid_until > pg_catalog.clock_timestamp() + interval '15 minutes') THEN
        RAISE EXCEPTION 'previous key overlap must be within fifteen minutes';
    END IF;

    SELECT key_material, revoked_at, allowed_context_types
      INTO existing_key, existing_revoked, existing_context_types
      FROM platform.security_context_keys
     WHERE key_id = requested_key_id;
    IF FOUND THEN
        IF existing_revoked IS NOT NULL
           OR NOT platform.secure_bytea_equal(existing_key, requested_key_material)
           OR existing_context_types IS DISTINCT FROM requested_context_types THEN
            RAISE EXCEPTION 'Platform context key ID is already bound to different material or scope';
        END IF;
        RETURN false;
    END IF;

    IF previous_valid_until IS NULL THEN
        UPDATE platform.security_context_keys
           SET valid_until = pg_catalog.clock_timestamp()
         WHERE revoked_at IS NULL
           AND valid_until IS NULL
           AND allowed_context_types && requested_context_types;
    ELSE
        UPDATE platform.security_context_keys
           SET valid_until = previous_valid_until
         WHERE revoked_at IS NULL
           AND valid_until IS NULL
           AND allowed_context_types && requested_context_types;
    END IF;

    INSERT INTO platform.security_context_keys(key_id, key_material, allowed_context_types)
    VALUES (requested_key_id, requested_key_material, requested_context_types);
    RETURN true;
END
$function$;

-- Keep the original three-argument API for controlled transitional tooling.
-- It provisions only non-actor contexts and delegates to the scoped function.
CREATE OR REPLACE FUNCTION platform.provision_security_context_key(
    requested_key_id text,
    requested_key_material bytea,
    previous_valid_until timestamptz DEFAULT NULL
)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, platform
AS $function$
BEGIN
    RETURN platform.provision_security_context_key(
        requested_key_id,
        requested_key_material,
        ARRAY['student', 'service', 'system_operation']::text[],
        previous_valid_until
    );
END
$function$;

-- Keep the SECURITY DEFINER boundary explicit: only the non-login
-- verifier owns and accesses key material. The provisioner role can execute
-- the narrowly scoped API but never reads or mutates the registry directly.
ALTER TABLE platform.security_context_keys OWNER TO platform_context_verifier;
ALTER FUNCTION platform.provision_security_context_key(text, bytea, text[], timestamptz)
    OWNER TO platform_context_verifier;
GRANT SELECT, INSERT, UPDATE ON TABLE platform.security_context_keys
    TO platform_context_verifier;
REVOKE ALL ON FUNCTION platform.provision_security_context_key(text, bytea, text[], timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.provision_security_context_key(text, bytea, text[], timestamptz)
    TO platform_key_provisioner;

-- user_system is a C0-era BYPASSRLS login. The User Service no longer opens
-- that connection: narrowly registered system operations now use user_runtime.
RESET ROLE;
SET LOCAL ROLE user_owner;
REVOKE USAGE ON SCHEMA "user" FROM user_system;
RESET ROLE;
SET LOCAL ROLE platform_owner;
REVOKE USAGE ON SCHEMA platform FROM user_system;
RESET ROLE;
SET LOCAL ROLE platform_owner;
REVOKE CREATE ON SCHEMA platform FROM platform_context_verifier;
RESET ROLE;
