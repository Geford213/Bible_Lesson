-- Future migrations revoke runtime privileges by default. Grant only the
-- operations needed by the bot receipt store, including retention cleanup.
GRANT SELECT, INSERT, UPDATE, DELETE
    ON TABLE telegram_update_receipts TO bible_runtime;
