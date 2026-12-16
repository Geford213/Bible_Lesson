-- Audit event inserts need sequence USAGE, not SELECT.
-- Keep runtime access to identity values as narrow as possible.
REVOKE SELECT ON SEQUENCE public.staff_audit_events_id_seq FROM bible_runtime;

DO $$
BEGIN
    IF NOT has_sequence_privilege('bible_runtime', 'public.staff_audit_events_id_seq', 'USAGE')
       OR has_sequence_privilege('bible_runtime', 'public.staff_audit_events_id_seq', 'SELECT')
       OR has_sequence_privilege('bible_runtime', 'public.staff_audit_events_id_seq', 'UPDATE') THEN
        RAISE EXCEPTION 'bible_runtime must have USAGE only on staff_audit_events_id_seq';
    END IF;
END
$$;
