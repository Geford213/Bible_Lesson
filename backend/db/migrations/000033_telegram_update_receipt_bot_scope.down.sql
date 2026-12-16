DELETE FROM telegram_update_receipts
WHERE bot_key <> 'learning';

ALTER TABLE telegram_update_receipts
    DROP CONSTRAINT telegram_update_receipts_pkey;

ALTER TABLE telegram_update_receipts
    DROP COLUMN bot_key;

ALTER TABLE telegram_update_receipts
    ADD CONSTRAINT telegram_update_receipts_pkey PRIMARY KEY (update_id);
