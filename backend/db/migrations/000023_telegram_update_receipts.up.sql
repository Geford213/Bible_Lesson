CREATE TABLE telegram_update_receipts (
    update_id BIGINT PRIMARY KEY CHECK (update_id > 0),
    processing_token UUID,
    lease_until TIMESTAMPTZ,
    processed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT telegram_update_receipts_claim_pair_check
        CHECK ((processing_token IS NULL) = (lease_until IS NULL)),
    CONSTRAINT telegram_update_receipts_processed_check
        CHECK (processed_at IS NULL OR (processing_token IS NULL AND lease_until IS NULL))
);

CREATE INDEX telegram_update_receipts_processed_at_idx
    ON telegram_update_receipts (processed_at)
    WHERE processed_at IS NOT NULL;
