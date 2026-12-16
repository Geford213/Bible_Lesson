-- Restore the sequence permissions granted by migration 000030.
GRANT USAGE, SELECT ON SEQUENCE public.staff_audit_events_id_seq TO bible_runtime;
