REVOKE SELECT, INSERT, UPDATE
    ON TABLE telegram_update_receipts FROM bible_runtime;
REVOKE ALL ON FUNCTION public.prune_telegram_update_receipts() FROM bible_runtime, PUBLIC;
DROP FUNCTION IF EXISTS public.prune_telegram_update_receipts();
