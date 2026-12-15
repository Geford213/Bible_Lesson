-- The runtime role may use receipts but must not be able to delete arbitrary
-- deduplication records. Pruning is delegated to a narrowly scoped definer
-- function owned by the migration role.
CREATE FUNCTION public.prune_telegram_update_receipts()
RETURNS BIGINT
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $function$
DECLARE
    deleted_count BIGINT;
BEGIN
    DELETE FROM public.telegram_update_receipts
    WHERE processed_at < pg_catalog.now() - interval '48 hours';
    GET DIAGNOSTICS deleted_count = ROW_COUNT;
    RETURN deleted_count;
END;
$function$;

REVOKE ALL ON FUNCTION public.prune_telegram_update_receipts() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.prune_telegram_update_receipts() TO bible_runtime;

GRANT SELECT, INSERT, UPDATE
    ON TABLE telegram_update_receipts TO bible_runtime;
