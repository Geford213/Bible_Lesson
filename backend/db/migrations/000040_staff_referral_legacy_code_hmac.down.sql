-- Intentionally irreversible: once plaintext legacy codes have been cleared,
-- dropping the HMAC column would permanently invalidate old Telegram invitation links.
DO $$
BEGIN
    RAISE EXCEPTION 'Migration 000040 is intentionally irreversible; reverting would discard HMACs required to validate legacy referral links';
END $$;
