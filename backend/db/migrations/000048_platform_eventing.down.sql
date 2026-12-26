-- Drop dependent state before its parent tables.
DROP TABLE IF EXISTS public.platform_event_inbox;
DROP TABLE IF EXISTS public.platform_event_deliveries;
DROP TABLE IF EXISTS public.platform_event_outbox_targets;
DROP TABLE IF EXISTS public.platform_event_outbox;
DROP TABLE IF EXISTS public.platform_event_aggregate_sequences;
