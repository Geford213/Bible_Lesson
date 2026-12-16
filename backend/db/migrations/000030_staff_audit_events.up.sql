CREATE TABLE public.staff_audit_events (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    actor_staff_id BIGINT REFERENCES public.staff_accounts(id) ON DELETE SET NULL,
    action TEXT NOT NULL CHECK (length(action) BETWEEN 1 AND 256),
    outcome TEXT NOT NULL CHECK (outcome IN ('success', 'denied', 'failure')),
    http_method TEXT NOT NULL CHECK (length(http_method) BETWEEN 1 AND 16),
    request_path TEXT NOT NULL CHECK (length(request_path) BETWEEN 1 AND 2048),
    status_code SMALLINT NOT NULL CHECK (status_code BETWEEN 100 AND 599),
    source_ip INET,
    user_agent TEXT NOT NULL DEFAULT '' CHECK (length(user_agent) <= 512)
);

CREATE INDEX staff_audit_events_occurred_idx
    ON public.staff_audit_events (occurred_at DESC, id DESC);
CREATE INDEX staff_audit_events_actor_idx
    ON public.staff_audit_events (actor_staff_id, id DESC)
    WHERE actor_staff_id IS NOT NULL;
CREATE INDEX staff_audit_events_action_idx
    ON public.staff_audit_events (action, id DESC);
CREATE INDEX staff_audit_events_denied_idx
    ON public.staff_audit_events (id DESC)
    WHERE outcome IN ('denied', 'failure');

-- The runtime application can append and read audit entries, but cannot alter
-- or delete historical records. The migration role remains the table owner.
REVOKE ALL ON TABLE public.staff_audit_events FROM PUBLIC;
REVOKE ALL ON SEQUENCE public.staff_audit_events_id_seq FROM PUBLIC;
GRANT SELECT, INSERT ON TABLE public.staff_audit_events TO bible_runtime;
GRANT USAGE, SELECT ON SEQUENCE public.staff_audit_events_id_seq TO bible_runtime;
