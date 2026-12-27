# TASK 4 — Public API, Gateway and Authentication Compatibility Audit

**Date:** 2026-12-27  
**Repository:** `Quantum103/Tele_arch`  
**Branch:** `audit/task-4-public-api`  
**Comparison baseline:** `audit/task-1-baseline` at `71442a52518959c4cdb877b58fb0e96dba2c81e4`  
**Legacy source:** `Quantum103/Telegramm-Bot` at `320948d0c9c3abd5eca55facce1a64d85a2ce3e6`

## Result

Static route comparison found **91 of 91 legacy public method/path registrations** in the migrated services. No original public method/path pair was missing. The complete method/path/owner/authentication inventory is maintained in [`gateway/API_INVENTORY.md`](../../gateway/API_INVENTORY.md): 2 health routes, 16 Auth routes, 35 User routes, 36 Lessons routes, and 2 importDOCX routes.

The original frontend API clients were compared against the monolith:
- `web/src/api.ts`: byte-identical to the legacy source.
- `web/src/MiniApp.tsx`: byte-identical to the legacy source.

No frontend URL, method, DTO contract, credentials setting, or Mini App init-data behavior was changed to conceal a backend compatibility regression.

## Gateway

Reviewed routing ownership, longest/specificity match, path boundaries, method, full path and raw query forwarding, body, cookies, arbitrary end-to-end headers, upstream response headers/body/status, and replacement of client-supplied `X-Internal-Service-Token`.

Existing regression coverage includes:
- route ownership and longest-match behavior;
- request/response transparency including cookies and `Set-Cookie`;
- blocking public access to `/internal/`;
- streaming flush behavior;
- WebSocket Upgrade;
- trusted/untrusted forwarded-header handling.

The proxy does not rewrite public paths. It delegates HTTP/WebSocket forwarding to Go's `httputil.ReverseProxy`, uses `FlushInterval = -1`, overwrites the internal service token, and trusts forwarded scheme/client metadata only from configured proxy CIDRs. Gateway upstream failures return a JSON 503 response; upstream application responses are otherwise passed through.

The browser API is same-origin. The reviewed public edge does not introduce a separate credentialed CORS contract; the service-level origin/CSRF checks remain authoritative.

## Authentication and account lifecycle

The migrated Auth Service exposes the legacy staff login, MFA verification, session inspection/revocation, logout, password change, MFA management and recovery-code routes. Staff auth uses opaque server-side sessions rather than a bearer access-token/refresh-token pair; there is no legacy public refresh-token endpoint to preserve.

Verified contract details:
- staff session lifetime: 12 hours;
- administrator idle timeout: 15 minutes;
- other staff idle timeout: 60 minutes;
- `staff_session` is HttpOnly, SameSite Strict, Secure according to deployment configuration, and scoped to `/api/v1/staff/`;
- `staff_csrf` is readable by the browser client, SameSite Strict, Secure according to deployment configuration, and scoped to `/`;
- unsafe cookie-authenticated requests retain same-origin and CSRF validation;
- password change, account deactivation and administrative credential/MFA reset invalidate affected sessions and pending authentication artifacts.

The staff lifecycle public endpoints are owned by User Service and delegate credential operations to Auth Service's internal, token-protected API. Production wiring constructs the concrete Auth application service with the PostgreSQL repository that implements provision, password reset, status change and administrative MFA reset; the internal handlers' fail-closed 503 branch is for a missing/incompatible dependency, not the normal configured path.

### MFA and trusted devices

MFA login is challenge-based. The challenge lifetime is 5 minutes, TOTP period is 30 seconds, and the account receives 10 recovery codes. Challenge use, TOTP counter advancement, recovery-code consumption and session creation are persisted through the Auth repository. Sensitive operations require fresh reauthentication/rate-limit checks.

The compared legacy source does **not** contain a separate trusted-device token, device-trust table, or three-day MFA bypass. The existing `mfa/device/rotation/*` endpoints rotate the TOTP authenticator; they are not trusted-device enrollment. No new trust bypass was introduced during this compatibility audit. A three-day trusted-device behavior would be a new business/security feature and cannot be described as legacy-compatible based on this source revision.

## Mini App authentication

Mini App authentication remains separate from staff web authentication:
- Telegram-signed `X-Telegram-Init-Data` is validated on session exchange;
- init-data replay protection is retained;
- the server issues an opaque `miniapp_session` cookie backed by a Redis digest;
- session lifetime is 12 hours;
- the HttpOnly, SameSite Strict cookie is scoped to `/api/v1/miniapp/`;
- private requests bind the cookie to the signed Telegram identity;
- logout revokes the session.

The Mini App frontend still sends the signed init data and `credentials: same-origin`. No staff CSRF token is substituted for Telegram authentication.

## User, role and referral compatibility

The migrated User Service retains the legacy student/staff management, curator assignment, profile/conversation, Telegram linking/preferences, referrals, and permission-scoped routes. Staff lifecycle is split across User (business roles and staff management orchestration) and Auth (credentials and authentication artifacts), while the public endpoints remain at their original paths.

Static route checks confirm that the old student, curator, administrator, referral and staff endpoints remain registered. Additional public aliases found in the migrated services are additive and do not replace legacy endpoints.

## DOCX multipart regression and fix

A concrete Nginx routing gap was found: the standalone preview upload had a dedicated 8 MiB + 64 KiB multipart location, but the course-specific path `/api/v1/staff/admin/courses/{courseID}/import/docx` fell through to the generic `/api/` location and inherited Nginx's much smaller default body limit.

Fixed in `nginx/default.conf.template` by adding a dedicated course-import location with:
- `client_max_body_size 8454144`;
- `client_body_timeout 120s`;
- `proxy_request_buffering off`;
- 5-second connect and 120-second upstream read/send timeouts;
- the same host, forwarded, cookie, internal proxy and response header handling as the existing upload route.

The preview route now also has `client_body_timeout 120s`, so both DOCX entry points share the same upload/body timeout policy. The DOCX handler continues to require `multipart/form-data` with a boundary, a single `document` part and a `.docx` filename; the Gateway must not parse/rebuild the multipart body.

## Regression tests added

- Ported monolith staff-auth service tests into Auth Service: login/invalid credentials, session/logout, password change and session invalidation.
- Ported MFA service tests: TOTP vectors/windows, challenge/recovery-code handling and session metadata.
- Ported staff-referral tests into User Service.
- Added User Service management tests for curator assignment/removal, student labels, role assignment/revocation, staff provisioning/activation saga, account status, password reset and administrative MFA reset.
- Added Auth HTTP security tests for staff/Mini App cookie attributes and expiry, logout cookie clearing, CSRF header/cookie/session-digest matching, duplicate CSRF credentials and same-origin/forwarded-scheme checks.
- Added Gateway multipart transparency test asserting boundary-bearing Content-Type, filename/body bytes, method, query, cookies, CSRF/custom headers, Content-Length and response status/body/headers.
- Added DOCX multipart handler tests for missing boundary, wrong form field and non-multipart content.

Existing Gateway tests already cover route mapping, cookies, headers, response status/body, streaming, WebSocket upgrade and forwarded-header trust boundaries.

## Validation status and limitations

Route/client comparisons were completed from the source files and registrations. No live staging/browser/API end-to-end run was available in this audit environment, and the newly added Go tests were not run locally.

GitHub Actions was triggered for Go modules, frontend build and container/Nginx validation. Both the initial attempts and explicit reruns ended before job execution: GitHub reported `runner_id = 0`, an empty runner name and no job steps for the affected jobs; workflow job logs were unavailable. Therefore CI is **not verified** and the workflow failures must not be interpreted as evidence that the new tests passed or failed. Re-run CI in an environment where GitHub assigns runners before merging.

## Commits

- `3d17191860ac4fe8324c70c8531d50d5929985e1` — proxy/multipart tests, Auth regression tests, User referral tests and course DOCX Nginx location.
- `9072e8e6dd8765920aa70c5a83be0aeca7848ba1` — matching 120-second request-body timeout for the preview upload path.
- This report is committed separately after those changes.

`main` was not modified.
