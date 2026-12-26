-- Run this file through psql as bible_runtime, bible_staff, or bible_worker.
-- RLS_CONTEXT_SIGNING_KEY_HEX must match the key installed in rls_private.
\set ON_ERROR_STOP on
\getenv signing_key_hex RLS_CONTEXT_SIGNING_KEY_HEX

SELECT
    NOT pg_catalog.has_schema_privilege(session_user, 'rls_private', 'USAGE')
    AND NOT pg_catalog.has_table_privilege(
        session_user,
        (
            SELECT relation.oid
            FROM pg_catalog.pg_class AS relation
            JOIN pg_catalog.pg_namespace AS namespace
              ON namespace.oid = relation.relnamespace
            WHERE namespace.nspname = 'rls_private'
              AND relation.relname = 'rls_context_signing_keys'
        ),
        'SELECT'
    ) AS key_store_is_private
\gset
\if :key_store_is_private
\else
    \echo 'ERROR: application login can access the RLS verification key store.'
    SELECT 1 / 0;
\endif

SELECT public.app_rls_context_is_valid() AS initially_invalid
\gset
\if :initially_invalid
    \echo 'ERROR: a fresh application session unexpectedly has an RLS context.'
    SELECT 1 / 0;
\endif

BEGIN;

-- The transaction ID must be obtained inside this transaction and signed into
-- the payload that is installed with transaction-local settings.
SELECT
    pg_catalog.txid_current() AS context_txid,
    pg_catalog.to_char(pg_catalog.clock_timestamp(), 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS context_issued_at,
    pg_catalog.to_char(pg_catalog.clock_timestamp() + INTERVAL '4 minutes', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS context_expires_at
\gset

SELECT pg_catalog.json_build_object(
    'version', 1,
    'key_id', :'key_id',
    'actor_id', :'actor_id'::BIGINT,
    'actor_type', :'actor_type',
    'scope', :'scope',
    'transaction_id', :'context_txid'::BIGINT,
    'issued_at', :'context_issued_at',
    'expires_at', :'context_expires_at'
)::TEXT AS valid_payload
\gset

SELECT pg_catalog.encode(
    public.hmac(
        pg_catalog.convert_to(:'valid_payload', 'UTF8'),
        pg_catalog.decode(:'signing_key_hex', 'hex'),
        'sha256'
    ),
    'hex'
) AS valid_signature
\gset

SELECT pg_catalog.set_config('app.rls_context_payload', :'valid_payload', TRUE);
SELECT pg_catalog.set_config('app.rls_context_signature', :'valid_signature', TRUE);

-- Safe diagnostics: never emit the signing key or its raw bytes.
SELECT
    session_user AS authenticated_login,
    current_user AS effective_login,
    pg_catalog.txid_current() = :'context_txid'::BIGINT AS transaction_id_matches,
    :'valid_payload'::JSONB ->> 'version' = '1' AS version_matches,
    :'valid_payload'::JSONB ->> 'key_id' = :'key_id' AS key_id_matches,
    :'valid_payload'::JSONB ->> 'actor_type' = :'actor_type' AS actor_type_matches,
    :'valid_payload'::JSONB ->> 'scope' = :'scope' AS scope_matches,
    (:'valid_payload'::JSONB ->> 'actor_id') ~ '^[1-9][0-9]{0,18}$' AS actor_id_format_valid,
    (:'valid_payload'::JSONB ->> 'transaction_id') ~ '^[1-9][0-9]{0,18}$' AS transaction_id_format_valid,
    (:'valid_payload'::JSONB ->> 'expires_at')::TIMESTAMPTZ
        - (:'valid_payload'::JSONB ->> 'issued_at')::TIMESTAMPTZ <= INTERVAL '5 minutes' AS ttl_valid,
    (:'valid_payload'::JSONB ->> 'expires_at')::TIMESTAMPTZ > pg_catalog.clock_timestamp() AS not_expired,
    (:'valid_payload'::JSONB ->> 'issued_at')::TIMESTAMPTZ <= pg_catalog.clock_timestamp() + INTERVAL '30 seconds' AS issued_at_valid,
    pg_catalog.octet_length(:'valid_signature') = 64 AS signature_length_valid,
    :'valid_signature' ~ '^[0-9a-f]{64}$' AS signature_format_valid,
    pg_catalog.encode(
        public.hmac(
            pg_catalog.convert_to(:'valid_payload', 'UTF8'),
            pg_catalog.decode(:'signing_key_hex', 'hex'),
            'sha256'
        ),
        'hex'
    ) = :'valid_signature' AS hmac_matches;

SELECT
    public.app_rls_context_is_valid() AS context_valid,
    public.app_rls_context_actor_id() AS context_actor_id,
    public.app_rls_context_actor_type() AS context_actor_type,
    public.app_rls_context_scope() AS context_scope,
    public.app_rls_context_allows_student(:'actor_id'::BIGINT) AS allows_own_student,
    public.app_rls_context_allows_student(:'actor_id'::BIGINT + 1) AS allows_other_student
\gset

\if :expect_valid
    \if :context_valid
    \else
        \echo 'ERROR: correctly signed context was rejected.'
        SELECT 1 / 0;
    \endif
    SELECT :'context_actor_id' = :'actor_id' AS actor_id_matches,
           :'context_actor_type' = :'actor_type' AS actor_type_matches,
           :'context_scope' = :'scope' AS scope_matches
    \gset
    \if :actor_id_matches
    \else
        \echo 'ERROR: actor ID helper returned a different actor.'
        SELECT 1 / 0;
    \endif
    \if :actor_type_matches
    \else
        \echo 'ERROR: actor type helper returned a different actor type.'
        SELECT 1 / 0;
    \endif
    \if :scope_matches
    \else
        \echo 'ERROR: scope helper returned a different scope.'
        SELECT 1 / 0;
    \endif
    \if :expect_student
        \if :allows_own_student
        \else
            \echo 'ERROR: student context cannot access its own student ID.'
            SELECT 1 / 0;
        \endif
        \if :allows_other_student
            \echo 'ERROR: student context can access another student ID.'
            SELECT 1 / 0;
        \endif
    \else
        \if :allows_own_student
            \echo 'ERROR: staff/worker context was accepted by the student ownership helper.'
            SELECT 1 / 0;
        \endif
        \if :allows_other_student
            \echo 'ERROR: staff/worker context was accepted by the student ownership helper.'
            SELECT 1 / 0;
        \endif
    \endif
\else
    \if :context_valid
        \echo 'ERROR: a context signed for another database login was accepted.'
        SELECT 1 / 0;
    \endif
    COMMIT;
    \echo 'PASS: a correctly signed context for another database login is rejected.'
    \quit
\endif

-- Claim tampering without re-signing must fail HMAC verification.
SELECT pg_catalog.jsonb_set(
    :'valid_payload'::JSONB,
    '{actor_id}',
    pg_catalog.to_jsonb(:'actor_id'::BIGINT + 100)
)::TEXT AS tampered_payload
\gset
SELECT pg_catalog.set_config('app.rls_context_payload', :'tampered_payload', TRUE);
SELECT public.app_rls_context_is_valid() AS tampered_valid
\gset
\if :tampered_valid
    \echo 'ERROR: a modified actor_id was accepted with the original signature.'
    SELECT 1 / 0;
\endif

-- A correctly signed payload for another transaction must still be rejected.
SELECT pg_catalog.jsonb_set(
    :'valid_payload'::JSONB,
    '{transaction_id}',
    pg_catalog.to_jsonb(:'context_txid'::BIGINT + 1)
)::TEXT AS wrong_transaction_payload
\gset
SELECT pg_catalog.encode(
    public.hmac(
        pg_catalog.convert_to(:'wrong_transaction_payload', 'UTF8'),
        pg_catalog.decode(:'signing_key_hex', 'hex'),
        'sha256'
    ),
    'hex'
) AS wrong_transaction_signature
\gset
SELECT pg_catalog.set_config('app.rls_context_payload', :'wrong_transaction_payload', TRUE);
SELECT pg_catalog.set_config('app.rls_context_signature', :'wrong_transaction_signature', TRUE);
SELECT public.app_rls_context_is_valid() AS wrong_transaction_valid
\gset
\if :wrong_transaction_valid
    \echo 'ERROR: a context signed for a different transaction was accepted.'
    SELECT 1 / 0;
\endif

-- A correctly signed context whose lifetime exceeds five minutes must fail.
SELECT pg_catalog.json_build_object(
    'version', 1,
    'key_id', :'key_id',
    'actor_id', :'actor_id'::BIGINT,
    'actor_type', :'actor_type',
    'scope', :'scope',
    'transaction_id', :'context_txid'::BIGINT,
    'issued_at', pg_catalog.clock_timestamp(),
    'expires_at', pg_catalog.clock_timestamp() + INTERVAL '6 minutes'
)::TEXT AS long_lived_payload
\gset
SELECT pg_catalog.encode(
    public.hmac(
        pg_catalog.convert_to(:'long_lived_payload', 'UTF8'),
        pg_catalog.decode(:'signing_key_hex', 'hex'),
        'sha256'
    ),
    'hex'
) AS long_lived_signature
\gset
SELECT pg_catalog.set_config('app.rls_context_payload', :'long_lived_payload', TRUE);
SELECT pg_catalog.set_config('app.rls_context_signature', :'long_lived_signature', TRUE);
SELECT public.app_rls_context_is_valid() AS long_lived_valid
\gset
\if :long_lived_valid
    \echo 'ERROR: a context with a lifetime longer than five minutes was accepted.'
    SELECT 1 / 0;
\endif

-- A correctly signed but expired payload must fail closed.
WITH expired_clock AS (
    SELECT pg_catalog.clock_timestamp() AS now
)
SELECT pg_catalog.json_build_object(
    'version', 1,
    'key_id', :'key_id',
    'actor_id', :'actor_id'::BIGINT,
    'actor_type', :'actor_type',
    'scope', :'scope',
    'transaction_id', :'context_txid'::BIGINT,
    'issued_at', expired_clock.now - INTERVAL '10 minutes',
    'expires_at', expired_clock.now - INTERVAL '5 minutes'
)::TEXT AS expired_payload
FROM expired_clock
\gset
SELECT pg_catalog.encode(
    public.hmac(
        pg_catalog.convert_to(:'expired_payload', 'UTF8'),
        pg_catalog.decode(:'signing_key_hex', 'hex'),
        'sha256'
    ),
    'hex'
) AS expired_signature
\gset
SELECT pg_catalog.set_config('app.rls_context_payload', :'expired_payload', TRUE);
SELECT pg_catalog.set_config('app.rls_context_signature', :'expired_signature', TRUE);
SELECT public.app_rls_context_is_valid() AS expired_valid
\gset
\if :expired_valid
    \echo 'ERROR: an expired context was accepted.'
    SELECT 1 / 0;
\endif

-- Unknown key IDs must be rejected even if the HMAC is otherwise valid.
SELECT pg_catalog.jsonb_set(
    :'valid_payload'::JSONB,
    '{key_id}',
    '"unknown-regression-key"'::JSONB
)::TEXT AS unknown_key_payload
\gset
SELECT pg_catalog.encode(
    public.hmac(
        pg_catalog.convert_to(:'unknown_key_payload', 'UTF8'),
        pg_catalog.decode(:'signing_key_hex', 'hex'),
        'sha256'
    ),
    'hex'
) AS unknown_key_signature
\gset
SELECT pg_catalog.set_config('app.rls_context_payload', :'unknown_key_payload', TRUE);
SELECT pg_catalog.set_config('app.rls_context_signature', :'unknown_key_signature', TRUE);
SELECT public.app_rls_context_is_valid() AS unknown_key_valid
\gset
\if :unknown_key_valid
    \echo 'ERROR: a context using an unknown key ID was accepted.'
    SELECT 1 / 0;
\endif

-- Invalid JSON and an invalid signature must fail closed, not raise to RLS.
SELECT pg_catalog.set_config('app.rls_context_payload', '{"version":', TRUE);
SELECT pg_catalog.set_config('app.rls_context_signature', repeat('0', 64), TRUE);
SELECT public.app_rls_context_is_valid() AS malformed_valid
\gset
\if :malformed_valid
    \echo 'ERROR: malformed JSON context was accepted.'
    SELECT 1 / 0;
\endif


-- Forged legacy custom GUCs are not a signed RLS context. An untrusted caller
-- may set these values, but the signed helpers must continue to fail closed.
SELECT pg_catalog.set_config('app.rls_context_payload', '', TRUE);
SELECT pg_catalog.set_config('app.rls_context_signature', '', TRUE);
SELECT pg_catalog.set_config('app.rls_student_id', :'actor_id', TRUE);
SELECT pg_catalog.set_config('app.rls_telegram_id', '42424242', TRUE);
SELECT
    NOT public.app_rls_context_is_valid() AS forged_legacy_context_invalid,
    NOT public.app_rls_context_allows_student(:'actor_id'::BIGINT) AS forged_legacy_student_denied,
    public.app_rls_context_actor_id() IS NULL AS forged_legacy_actor_missing
\gset
\if :forged_legacy_context_invalid
\else
    \echo 'ERROR: forged unsigned legacy GUCs produced a valid signed context.'
    SELECT 1 / 0;
\endif
\if :forged_legacy_student_denied
\else
    \echo 'ERROR: forged unsigned legacy GUCs authorized a student row.'
    SELECT 1 / 0;
\endif
\if :forged_legacy_actor_missing
\else
    \echo 'ERROR: forged unsigned legacy GUCs produced a signed actor identity.'
    SELECT 1 / 0;
\endif

COMMIT;

-- SET LOCAL must discard both context values when the transaction ends.
SELECT public.app_rls_context_is_valid() AS context_survived_commit
\gset
\if :context_survived_commit
    \echo 'ERROR: transaction-local RLS context survived COMMIT.'
    SELECT 1 / 0;
\endif

\echo 'PASS: signed RLS context verification, tamper rejection, transaction binding, TTL, key ID, actor/login binding, ownership helper, and transaction-local cleanup.'
