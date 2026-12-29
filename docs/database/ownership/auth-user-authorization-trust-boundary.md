# Auth ↔ User authorization trust boundary

## Sources of truth

Auth owns staff credentials, authentication status, MFA, sessions, role definitions,
role assignments, effective permissions, and the monotonically increasing
authorization revision. User owns staff business profiles, student identity,
assignments, conversations, referrals, notifications, and the local
`staff_authorization_projection` read model.

User must not write Auth-owned role tables or treat the projection as an
authorization authority. User obtains role/permission snapshots through the
versioned Auth internal API. Projection writes are accepted only in the signed
User service RLS context and only from application paths that have validated
the Auth response.

## Staff actor validation and mutation

For a public staff request, User's staff-session middleware sends the opaque
staff session to Auth's session-validation endpoint. It then fetches the
versioned staff authorization snapshot and rejects inactive accounts, expired
sessions, missing MFA validation, unknown/malformed snapshot fields, or
accounts without an allowed staff role. The resulting staff ID and current
authorization revision are attached to server-side request context and to the
signed PostgreSQL actor context.

Role grant/revoke handlers derive `actor_staff_id` only from this middleware
context. They do not accept it from the public request body. They require a
single 64-character hexadecimal `Idempotency-Key` and persist its command
identity, target, operation, role, and first observed target revision in the
User-owned command ledger before calling Auth.

Auth's internal endpoints authenticate the peer as `user-service` using the
internal service token and require contract version 1 plus request, correlation,
and idempotency metadata. Auth independently rechecks that the asserted actor
account is active and currently has the administrator role; it locks the actor
account and active administrator assignment while performing the target
revision-checked mutation. It locks the target account, compares the target's
`authorization_revision`, and increments that same target revision only when
the assignment changes.

## Explicit service trust assumption

The internal service token proves that the caller is the User Service. It does
**not** independently prove an end-user staff session, MFA, or the real-world
identity of `actor_staff_id`. The current versioned mutation contract passes
`actor_staff_id` as a User Service assertion. The trust boundary is therefore:

1. Auth validates the user's session and current snapshot when User handles the
   public request.
2. User binds the validated identity to server-side middleware context and
   signed actor RLS context.
3. User sends the actor ID to Auth over the authenticated User-to-Auth channel.
4. Auth checks the asserted actor's current active administrator assignment
   under row locks and validates the target revision.

A compromised User Service process or leaked User internal token could assert
the ID of another currently active administrator. The Auth mutation API does
not claim independent end-user session validation. Any future requirement to
remove this trust assumption must change the contract to carry a verifiable
Auth-issued actor/session proof, not merely the internal service token.

## Idempotency and recovery

The public key is durable in User before the first Auth call. User stores the
first target revision and never replaces it on a retry. The exact same key and
revision are sent to Auth after timeouts, lost responses, and process restarts.
Auth maps the key to a stable command UUID and atomically stores the command
payload/result together with role assignment, authorization revision, security
event, and audit outbox effects. Reusing the key with a different actor, target,
operation, or role is a conflict.

The User ledger is not a distributed transaction. If an Auth response is lost,
User retains its pending command and safely replays it. If projection refresh
fails after Auth committed, retry replays the Auth command and refreshes the
projection again. User and Auth each commit only their own PostgreSQL state.

Auth returns two distinct revision values for an idempotent mutation:
`command_resulting_revision` is the immutable revision produced by the
idempotency key (equal to the expected revision for a no-op, or expected + 1
for a changed assignment), while `authorization_revision` describes the
current target snapshot returned with the response. A later command may advance
the current snapshot beyond the original command result. User stores the former
in its command ledger and projects the latter. It must not infer the result of
an old grant/revoke from whether the role is still present in a newer snapshot.

## Projection consistency

The User projection stores Auth status, role codes, effective permission codes,
login email, and authorization revision. Updates apply only when the incoming
revision is greater than the stored revision, so an older delayed response
cannot overwrite a newer snapshot. Staff actors may read only their own
current projection row; service context is required for projection writes.
