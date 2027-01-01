-- 020008: remove the redundant single-column response-wait FK.
-- The composite (response_wait_id, response_wait_generation) FK already
-- enforces the reference and clears both columns together on parent deletion.
-- Keeping the inline single-column FK makes PostgreSQL clear only
-- response_wait_id first, temporarily violating the pair CHECK constraint.
SET LOCAL ROLE user_owner;

ALTER TABLE "user".conversation_message_deliveries
    DROP CONSTRAINT IF EXISTS conversation_message_deliveries_response_wait_id_fkey;
