-- Intentionally irreversible: expanding referral tokens again would
-- make generated Telegram start parameters exceed Telegram's 64-character limit.
DO $$
BEGIN
    RAISE EXCEPTION 'Migration 000022 is intentionally irreversible; longer referral tokens cannot be used in Telegram deep links';
END $$;
