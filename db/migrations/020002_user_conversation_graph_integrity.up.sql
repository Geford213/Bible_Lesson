-- 020002: bind every delivery to its message conversation and, when present,
-- bind its response wait to that same conversation. Backfill precedes constraints.
SET LOCAL ROLE user_owner;

ALTER TABLE "user".conversation_response_waits
    ADD CONSTRAINT user_conversation_response_wait_id_generation_conversation_uq
    UNIQUE (id, generation, conversation_id);

-- user_owner must see all pre-existing deliveries to backfill the new column.
-- RLS stays enabled; FORCE is restored before the migration completes.
ALTER TABLE "user".conversation_message_deliveries
    NO FORCE ROW LEVEL SECURITY;

ALTER TABLE "user".conversation_message_deliveries
    ADD COLUMN conversation_id bigint;

UPDATE "user".conversation_message_deliveries AS delivery
   SET conversation_id = message.conversation_id
  FROM "user".conversation_messages AS message
 WHERE message.id = delivery.message_id;

DO $migration$
BEGIN
    IF EXISTS (
        SELECT 1
          FROM "user".conversation_message_deliveries
         WHERE conversation_id IS NULL
    ) THEN
        RAISE EXCEPTION '020002 could not backfill conversation_id for every delivery';
    END IF;

    IF EXISTS (
        SELECT 1
          FROM "user".conversation_message_deliveries
         WHERE (response_wait_id IS NULL) <> (response_wait_generation IS NULL)
    ) THEN
        RAISE EXCEPTION '020002 found a partially populated response-wait reference';
    END IF;
END
$migration$;

ALTER TABLE "user".conversation_message_deliveries
    ALTER COLUMN conversation_id SET NOT NULL;

ALTER TABLE "user".conversation_message_deliveries
    ADD CONSTRAINT user_conversation_delivery_message_conversation_fk
        FOREIGN KEY (message_id, conversation_id)
        REFERENCES "user".conversation_messages(id, conversation_id)
        ON DELETE CASCADE,
    ADD CONSTRAINT user_conversation_delivery_wait_message_conversation_fk
        FOREIGN KEY (response_wait_id, response_wait_generation, conversation_id)
        REFERENCES "user".conversation_response_waits(id, generation, conversation_id)
        ON DELETE NO ACTION
        DEFERRABLE INITIALLY DEFERRED,
    ADD CONSTRAINT user_conversation_delivery_response_wait_pair
        CHECK (
            (response_wait_id IS NULL AND response_wait_generation IS NULL)
            OR (response_wait_id IS NOT NULL AND response_wait_generation IS NOT NULL)
        );

CREATE INDEX user_conversation_delivery_message_conversation_idx
    ON "user".conversation_message_deliveries(message_id, conversation_id);
CREATE INDEX user_conversation_delivery_wait_conversation_idx
    ON "user".conversation_message_deliveries(
        response_wait_id, response_wait_generation, conversation_id
    )
    WHERE response_wait_id IS NOT NULL;

CREATE FUNCTION "user".set_conversation_delivery_conversation_id()
RETURNS trigger
LANGUAGE plpgsql
SECURITY INVOKER
SET search_path = pg_catalog, "user"
AS $function$
DECLARE
    message_conversation_id bigint;
BEGIN
    SELECT message.conversation_id
      INTO message_conversation_id
      FROM "user".conversation_messages AS message
     WHERE message.id = NEW.message_id;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'conversation delivery references a missing message'
            USING ERRCODE = '23503';
    END IF;

    IF NEW.conversation_id IS NOT NULL
       AND NEW.conversation_id <> message_conversation_id THEN
        RAISE EXCEPTION 'conversation delivery and message belong to different conversations'
            USING ERRCODE = '23514';
    END IF;

    NEW.conversation_id := message_conversation_id;
    RETURN NEW;
END
$function$;

REVOKE ALL ON FUNCTION "user".set_conversation_delivery_conversation_id() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION "user".set_conversation_delivery_conversation_id() TO user_runtime;

CREATE TRIGGER user_conversation_delivery_conversation_guard
    BEFORE INSERT OR UPDATE OF message_id, conversation_id
    ON "user".conversation_message_deliveries
    FOR EACH ROW
    EXECUTE FUNCTION "user".set_conversation_delivery_conversation_id();

ALTER TABLE "user".conversation_message_deliveries
    FORCE ROW LEVEL SECURITY;
