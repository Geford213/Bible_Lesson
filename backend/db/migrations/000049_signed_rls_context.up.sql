-- Signed, short-lived, transaction-bound RLS context verification.
-- Migration 000048 is intentionally left available for the adjacent platform
-- stream; this security foundation is numbered 000049.

DO $$
DECLARE
    v_role_name TEXT;
    v_is_superuser BOOLEAN;
    v_bypasses_rls BOOLEAN;
BEGIN
    IF current_user <> 'bible_migrator' THEN
        RAISE EXCEPTION
            '000049 must be applied by bible_migrator (current_user=%)',
            current_user;
    END IF;

    FOREACH v_role_name IN ARRAY ARRAY[
        'bible_runtime',
        'bible_staff',
        'bible_worker',
        'bible_migrator'
    ]
    LOOP
        SELECT rolsuper, rolbypassrls
        INTO v_is_superuser, v_bypasses_rls
        FROM pg_catalog.pg_roles
        WHERE rolname = v_role_name;

        IF NOT FOUND THEN
            RAISE EXCEPTION 'required database role % is missing; run role bootstrap first', v_role_name;
        END IF;

        IF v_is_superuser OR v_bypasses_rls THEN
            RAISE EXCEPTION
                'role % must be NOSUPERUSER and NOBYPASSRLS',
                v_role_name;
        END IF;
    END LOOP;
END
$$;

-- pgcrypto is used only inside a SECURITY DEFINER verifier. The signing key
-- itself is never granted to application roles.
CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_catalog.pg_extension extension
        JOIN pg_catalog.pg_namespace namespace
          ON namespace.oid = extension.extnamespace
        WHERE extension.extname = 'pgcrypto'
          AND namespace.nspname = 'public'
    ) THEN
        RAISE EXCEPTION 'pgcrypto must be installed in schema public for public.hmac(bytea, bytea, text)';
    END IF;
END
$$;

CREATE SCHEMA rls_private AUTHORIZATION bible_migrator;
REVOKE ALL ON SCHEMA rls_private FROM PUBLIC;

CREATE TABLE rls_private.rls_context_signing_keys (
    key_id TEXT PRIMARY KEY
        CHECK (key_id ~ '^[A-Za-z0-9._-]{1,64}$'),
    verification_key BYTEA NOT NULL
        CHECK (octet_length(verification_key) >= 32),
    not_before TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    verify_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT rls_context_key_window_check
        CHECK (verify_until IS NULL OR verify_until > not_before)
);

COMMENT ON TABLE rls_private.rls_context_signing_keys IS
    'HMAC-SHA256 verification keys. Access is restricted to SECURITY DEFINER functions owned by bible_migrator.';
COMMENT ON COLUMN rls_private.rls_context_signing_keys.verification_key IS
    'Secret HMAC key material; never grant SELECT to application database roles.';

REVOKE ALL ON TABLE rls_private.rls_context_signing_keys FROM PUBLIC, bible_runtime, bible_staff, bible_worker;

-- Return the authenticated JSON claims, or NULL for any invalid/missing
-- context. The HMAC covers the exact UTF-8 payload bytes supplied by Go.
-- Both settings must be installed with SET LOCAL inside the transaction whose
-- txid_current() value was included in the signed payload.
CREATE FUNCTION rls_private.read_verified_context()
RETURNS JSONB
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, public, rls_private
AS $$
DECLARE
    v_payload TEXT;
    v_signature TEXT;
    v_doc JSONB;
    v_key_id TEXT;
    v_actor_type TEXT;
    v_scope TEXT;
    v_actor_id BIGINT;
    v_transaction_id BIGINT;
    v_issued_at TIMESTAMPTZ;
    v_expires_at TIMESTAMPTZ;
    v_now TIMESTAMPTZ;
    v_key BYTEA;
    v_expected_signature BYTEA;
    v_received_signature BYTEA;
    v_diff INTEGER := 0;
    v_index INTEGER;
BEGIN
    v_payload := pg_catalog.current_setting('app.rls_context_payload', TRUE);
    v_signature := pg_catalog.current_setting('app.rls_context_signature', TRUE);

    IF v_payload IS NULL
       OR v_payload = ''
       OR pg_catalog.octet_length(pg_catalog.convert_to(v_payload, 'UTF8')) > 4096
       OR v_signature IS NULL
       OR v_signature !~ '^[0-9a-f]{64}$' THEN
        RETURN NULL;
    END IF;

    v_doc := v_payload::JSONB;
    IF pg_catalog.jsonb_typeof(v_doc) IS DISTINCT FROM 'object' THEN
        RETURN NULL;
    END IF;

    IF v_doc ->> 'version' IS DISTINCT FROM '1' THEN
        RETURN NULL;
    END IF;

    v_key_id := v_doc ->> 'key_id';
    IF v_key_id IS NULL OR v_key_id !~ '^[A-Za-z0-9._-]{1,64}$' THEN
        RETURN NULL;
    END IF;

    v_actor_type := v_doc ->> 'actor_type';
    v_scope := v_doc ->> 'scope';
    IF v_scope IS NULL OR pg_catalog.length(v_scope) > 128
       OR v_scope !~ '^[A-Za-z0-9_.:-]{1,128}$' THEN
        RETURN NULL;
    END IF;

    -- Bind the context to the authenticating login, not current_user (which
    -- changes to bible_migrator while a SECURITY DEFINER function is running).
    IF NOT (
        (session_user = 'bible_runtime'
            AND v_actor_type = 'student'
            AND v_scope = 'student:self')
        OR
        (session_user = 'bible_staff'
            AND v_actor_type = 'staff'
            AND v_scope ~ '^staff:[A-Za-z0-9_.:-]+$')
        OR
        (session_user = 'bible_worker'
            AND v_actor_type = 'worker'
            AND v_scope ~ '^worker:[A-Za-z0-9_.:-]+$')
    ) THEN
        RETURN NULL;
    END IF;

    IF (v_doc ->> 'actor_id') IS NULL
       OR (v_doc ->> 'actor_id') !~ '^[1-9][0-9]{0,18}$'
       OR (v_doc ->> 'transaction_id') IS NULL
       OR (v_doc ->> 'transaction_id') !~ '^[1-9][0-9]{0,18}$'
       OR (v_doc ->> 'issued_at') IS NULL
       OR (v_doc ->> 'expires_at') IS NULL THEN
        RETURN NULL;
    END IF;

    v_actor_id := (v_doc ->> 'actor_id')::BIGINT;
    v_transaction_id := (v_doc ->> 'transaction_id')::BIGINT;
    v_issued_at := (v_doc ->> 'issued_at')::TIMESTAMPTZ;
    v_expires_at := (v_doc ->> 'expires_at')::TIMESTAMPTZ;
    v_now := pg_catalog.clock_timestamp();

    IF v_actor_id <= 0
       OR v_transaction_id <= 0
       OR v_transaction_id <> pg_catalog.txid_current()
       OR v_expires_at <= v_issued_at
       OR v_expires_at - v_issued_at > INTERVAL '5 minutes'
       OR v_issued_at > v_now + INTERVAL '30 seconds'
       OR v_expires_at <= v_now THEN
        RETURN NULL;
    END IF;

    SELECT signing_key.verification_key
    INTO v_key
    FROM rls_private.rls_context_signing_keys AS signing_key
    WHERE signing_key.key_id = v_key_id
      AND signing_key.not_before <= v_now
      AND (signing_key.verify_until IS NULL OR signing_key.verify_until > v_now);

    IF NOT FOUND OR v_key IS NULL THEN
        RETURN NULL;
    END IF;

    v_received_signature := pg_catalog.decode(v_signature, 'hex');
    v_expected_signature := public.hmac(
        pg_catalog.convert_to(v_payload, 'UTF8'),
        v_key,
        'sha256'
    );

    IF pg_catalog.octet_length(v_received_signature) <> 32
       OR pg_catalog.octet_length(v_expected_signature) <> 32 THEN
        RETURN NULL;
    END IF;

    -- Compare all signature bytes to avoid an early-exit byte comparison.
    FOR v_index IN 0..31 LOOP
        v_diff := v_diff
            | (pg_catalog.get_byte(v_received_signature, v_index)
               # pg_catalog.get_byte(v_expected_signature, v_index));
    END LOOP;

    IF v_diff <> 0 THEN
        RETURN NULL;
    END IF;

    RETURN v_doc;
EXCEPTION
    WHEN OTHERS THEN
        -- Malformed claims, invalid casts, bad encodings, and verifier errors
        -- must fail closed instead of turning an RLS predicate into an error.
        RETURN NULL;
END;
$$;

CREATE FUNCTION rls_private.verify_context()
RETURNS BOOLEAN
LANGUAGE SQL
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, public, rls_private
AS $$
    SELECT rls_private.read_verified_context() IS NOT NULL
$$;

REVOKE ALL ON FUNCTION rls_private.read_verified_context() FROM PUBLIC, bible_runtime, bible_staff, bible_worker;
REVOKE ALL ON FUNCTION rls_private.verify_context() FROM PUBLIC, bible_runtime, bible_staff, bible_worker;

CREATE FUNCTION public.app_rls_context_is_valid()
RETURNS BOOLEAN
LANGUAGE SQL
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, public, rls_private
AS $$
    SELECT rls_private.verify_context()
$$;

CREATE FUNCTION public.app_rls_context_actor_id()
RETURNS BIGINT
LANGUAGE SQL
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, public, rls_private
AS $$
    SELECT (rls_private.read_verified_context() ->> 'actor_id')::BIGINT
$$;

CREATE FUNCTION public.app_rls_context_actor_type()
RETURNS TEXT
LANGUAGE SQL
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, public, rls_private
AS $$
    SELECT rls_private.read_verified_context() ->> 'actor_type'
$$;

CREATE FUNCTION public.app_rls_context_scope()
RETURNS TEXT
LANGUAGE SQL
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, public, rls_private
AS $$
    SELECT rls_private.read_verified_context() ->> 'scope'
$$;

-- Student row ownership only. Staff and worker authorization remains
-- fail-closed until their explicit permission policies are introduced.
CREATE FUNCTION public.app_rls_context_allows_student(p_student_id BIGINT)
RETURNS BOOLEAN
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = pg_catalog, public, rls_private
AS $$
DECLARE
    v_doc JSONB;
BEGIN
    IF p_student_id IS NULL OR p_student_id <= 0 THEN
        RETURN FALSE;
    END IF;

    v_doc := rls_private.read_verified_context();
    IF v_doc IS NULL THEN
        RETURN FALSE;
    END IF;

    RETURN v_doc ->> 'actor_type' = 'student'
       AND (v_doc ->> 'actor_id')::BIGINT = p_student_id
       AND v_doc ->> 'scope' = 'student:self';
END;
$$;

REVOKE ALL ON FUNCTION public.app_rls_context_is_valid() FROM PUBLIC;
REVOKE ALL ON FUNCTION public.app_rls_context_actor_id() FROM PUBLIC;
REVOKE ALL ON FUNCTION public.app_rls_context_actor_type() FROM PUBLIC;
REVOKE ALL ON FUNCTION public.app_rls_context_scope() FROM PUBLIC;
REVOKE ALL ON FUNCTION public.app_rls_context_allows_student(BIGINT) FROM PUBLIC;

GRANT EXECUTE ON FUNCTION public.app_rls_context_is_valid() TO bible_runtime, bible_staff, bible_worker;
GRANT EXECUTE ON FUNCTION public.app_rls_context_actor_id() TO bible_runtime, bible_staff, bible_worker;
GRANT EXECUTE ON FUNCTION public.app_rls_context_actor_type() TO bible_runtime, bible_staff, bible_worker;
GRANT EXECUTE ON FUNCTION public.app_rls_context_scope() TO bible_runtime, bible_staff, bible_worker;
GRANT EXECUTE ON FUNCTION public.app_rls_context_allows_student(BIGINT) TO bible_runtime, bible_staff, bible_worker;
