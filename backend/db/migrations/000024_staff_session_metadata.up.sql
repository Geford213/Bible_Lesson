-- Add non-secret device metadata to staff sessions. Existing rows remain valid;
-- NULL metadata is displayed as an unknown/legacy device by the API.
ALTER TABLE staff_sessions
    ADD COLUMN user_agent TEXT,
    ADD COLUMN ip_address INET;
