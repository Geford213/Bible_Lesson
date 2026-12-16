ALTER TABLE telegram_update_receipts
    ADD COLUMN bot_key TEXT NOT NULL DEFAULT 'learning';

ALTER TABLE telegram_update_receipts
    DROP CONSTRAINT telegram_update_receipts_pkey;

ALTER TABLE telegram_update_receipts
    ADD CONSTRAINT telegram_update_receipts_pkey PRIMARY KEY (bot_key, update_id);
