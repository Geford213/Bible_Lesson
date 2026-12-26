-- Remove only the signed-context objects. pgcrypto is intentionally left
-- installed because it may also be used by unrelated application migrations.

REVOKE ALL ON FUNCTION public.app_rls_context_allows_student(BIGINT) FROM PUBLIC, bible_runtime, bible_staff, bible_worker;
REVOKE ALL ON FUNCTION public.app_rls_context_scope() FROM PUBLIC, bible_runtime, bible_staff, bible_worker;
REVOKE ALL ON FUNCTION public.app_rls_context_actor_type() FROM PUBLIC, bible_runtime, bible_staff, bible_worker;
REVOKE ALL ON FUNCTION public.app_rls_context_actor_id() FROM PUBLIC, bible_runtime, bible_staff, bible_worker;
REVOKE ALL ON FUNCTION public.app_rls_context_is_valid() FROM PUBLIC, bible_runtime, bible_staff, bible_worker;

DROP FUNCTION IF EXISTS public.app_rls_context_allows_student(BIGINT);
DROP FUNCTION IF EXISTS public.app_rls_context_scope();
DROP FUNCTION IF EXISTS public.app_rls_context_actor_type();
DROP FUNCTION IF EXISTS public.app_rls_context_actor_id();
DROP FUNCTION IF EXISTS public.app_rls_context_is_valid();

DROP FUNCTION IF EXISTS rls_private.verify_context();
DROP FUNCTION IF EXISTS rls_private.read_verified_context();
DROP TABLE IF EXISTS rls_private.rls_context_signing_keys;
DROP SCHEMA IF EXISTS rls_private;
