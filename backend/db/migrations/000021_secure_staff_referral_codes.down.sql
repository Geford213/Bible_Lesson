-- Intentionally irreversible: restoring c_<staff_id> would reintroduce
-- predictable bearer referral codes. Keep the database on the secure format.
DO $$
BEGIN
    RAISE EXCEPTION 'Migration 000021 is intentionally irreversible; reverting would restore guessable referral codes';
END $$;
