-- Legacy Telegram referral links are bearer tokens. Keep only a keyed digest at rest.
-- The application performs the one-time HMAC conversion because the key must stay
-- outside PostgreSQL; it clears each plaintext value in the same transaction.
ALTER TABLE public.staff_referral_codes
    ADD COLUMN legacy_code_hmac BYTEA,
    ADD CONSTRAINT staff_referral_codes_legacy_code_hmac_length_chk
        CHECK (legacy_code_hmac IS NULL OR octet_length(legacy_code_hmac) = 32),
    ADD CONSTRAINT staff_referral_codes_legacy_code_storage_chk
        CHECK (legacy_code IS NULL OR legacy_code_hmac IS NULL);

CREATE UNIQUE INDEX staff_referral_codes_legacy_code_hmac_uq
    ON public.staff_referral_codes (legacy_code_hmac)
    WHERE legacy_code_hmac IS NOT NULL;
