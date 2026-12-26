-- Seed or verify a database-side HMAC verification key after migration
-- 000049_signed_rls_context has created rls_private.rls_context_signing_keys.
--
-- Supply RLS_CONTEXT_KEY_ID and RLS_CONTEXT_SIGNING_KEY_HEX as environment
-- variables. psql reads them with \getenv so the secret is not included in
-- process arguments or SQL command history. Connect directly as bible_migrator.

\set ON_ERROR_STOP on
\getenv rls_context_key_id RLS_CONTEXT_KEY_ID
\getenv rls_context_signing_key_hex RLS_CONTEXT_SIGNING_KEY_HEX

SELECT session_user = 'bible_migrator' AS running_as_migrator
\gset
\if :running_as_migrator
\else
    \echo 'ERROR: connect directly as bible_migrator to seed RLS verification keys.'
    SELECT 1 / 0;
\endif


SELECT
    EXISTS (
        SELECT 1
        FROM public.schema_migrations
        WHERE version = 49
          AND dirty = FALSE
    )
    AND pg_catalog.to_regclass('rls_private.rls_context_signing_keys') IS NOT NULL
    AS migration_49_ready
\gset
\if :migration_49_ready
\else
    \echo 'ERROR: migration 000049_signed_rls_context must be clean before key seeding.'
    SELECT 1 / 0;
\endif

SELECT
    length(:'rls_context_key_id') BETWEEN 1 AND 64
    AND :'rls_context_key_id' ~ '^[A-Za-z0-9._-]+$'
    AND length(:'rls_context_signing_key_hex') >= 64
    AND length(:'rls_context_signing_key_hex') % 2 = 0
    AND :'rls_context_signing_key_hex' ~ '^[0-9A-Fa-f]+$'
    AS key_input_valid
\gset
\if :key_input_valid
\else
    \echo 'ERROR: RLS_CONTEXT_KEY_ID or RLS_CONTEXT_SIGNING_KEY_HEX is invalid; use a key ID and at least 32 bytes of hex key material.'
    SELECT 1 / 0;
\endif

-- Never overwrite a key ID. This makes the script safe to repeat and prevents
-- an accidental key replacement from invalidating contexts signed earlier.
INSERT INTO rls_private.rls_context_signing_keys (key_id, verification_key)
VALUES (
    :'rls_context_key_id',
    pg_catalog.decode(:'rls_context_signing_key_hex', 'hex')
)
ON CONFLICT (key_id) DO NOTHING;

SELECT EXISTS (
    SELECT 1
    FROM rls_private.rls_context_signing_keys
    WHERE key_id = :'rls_context_key_id'
      AND verification_key = pg_catalog.decode(:'rls_context_signing_key_hex', 'hex')
) AS supplied_key_matches
\gset
\if :supplied_key_matches
    \echo 'RLS context verification key is present and matches the supplied key ID.'
\else
    \echo 'ERROR: key ID already exists with different key material; choose a new ID to rotate keys.'
    SELECT 1 / 0;
\endif
