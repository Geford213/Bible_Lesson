# Security review and production blockers

Review basis: repository security review plus Stage 1, Stage 2 and Stage 3 hardening changes through November 28, 2026. This document describes code paths and CI checks, not a certification or penetration-test result.

## Controls implemented in the application

- Staff passwords use salted PBKDF2-HMAC-SHA256 with 600,000 iterations; the database stores password hashes, not clear passwords.
- Every staff account must complete authenticator-based TOTP MFA before receiving a staff session. TOTP seeds are AES-256-GCM encrypted with an independent `STAFF_MFA_ENCRYPTION_KEY`; five-minute password-authenticated challenges are single-use, challenge attempts are capped atomically at five, and the accepted TOTP counter is stored to prevent replay. Ten one-time recovery codes are shown once; only SHA-256 digests are stored and each code is consumed atomically.
- Staff sessions use cryptographically random opaque tokens. Only SHA-256 digests and the CSRF-token digest are stored server-side. The session cookie is HttpOnly, SameSite=Strict and Secure in the production server constructor, and responses are marked no-store.
- Staff writes require a same-origin Origin header and a CSRF token checked against the digest stored for that session. Staff routes are behind session middleware and role checks. The admin router defaults to administrator for writes; curated student listing has additional actor-specific filtering in the repository query.
- Failed-login limiting uses Redis and the API fails closed if the shared limiter is unavailable. This protects the current single-instance/Compose deployment; rate-limiter behaviour should be reviewed again before horizontal scaling or a different proxy topology.
- Staff creation and role/curator mutations are transactional and produce audit events. Role changes, password changes/resets and staff status changes revoke active sessions. The repository checks actor role in addition to HTTP middleware.
- New employee accounts receive a high-entropy temporary password, whose hash is stored in PostgreSQL. The raw temporary password is returned only by the creating/resetting HTTP request, is not logged, and is not stored in a durable server table. `must_change_password` makes normal staff routes unavailable until the user changes it. Password change invalidates active sessions.
- Case-insensitive duplicate email addresses are rejected by migration `000005_staff_management` before adding a unique index on `lower(email)`; if duplicates exist, migration fails closed for manual reconciliation.
- Curator access to student lists is filtered server-side to active assignments. Transfer/unassignment is performed in a transaction, the assignment history is preserved, active conversation ownership is synchronized, and changes are audited.
- DOCX import has bounds on uploaded/compressed/uncompressed data and archive-entry count; parser code rejects suspicious archive entries and strict XML constructs rather than extracting arbitrary files.
- SQL uses parameterized queries, and important relations use foreign keys, unique constraints and transactional updates.

## Known production blockers and limits

1. **Staff MFA is implemented in application code, but has not yet been deployed or production-validated.** The panel requires authenticator-based TOTP after password verification; first-time sign-in enrolls a TOTP factor, and subsequent sign-ins require TOTP or a one-time recovery code. Before public deployment, configure and back up the AES-256 encryption key, rehearse staff recovery, verify the live reverse-proxy/TLS setup, and perform independent security testing.
2. The bootstrap administrator can be initialized with `BOOTSTRAP_ADMIN_PASSWORD` from a protected environment/secret store or with a generated random password. Both paths set `must_change_password`. A generated password is stored only in the restricted `bootstrap_admin_secret` Docker volume and is emitted only by the explicit `docker compose run --rm --no-deps backend bootstrap-admin-password-once` operator command; it is not included in application logs or database plaintext. The volume is not encrypted at rest, so access to the Docker host, its backups, and Docker daemon remains a trusted-operator boundary. Keep configured environment secrets out of logs, deployment manifests, and CI artifacts.
3. Initial passwords are delivered out of band by an operator through the one-time local command or protected deployment secret; there is no email/SMS invitation channel. This avoids introducing an unconfigured email dependency and requires an immediate password change followed by mandatory staff MFA.
4. Automated AI evaluation is not implemented; answer attempts can remain `pending`. Student↔curator messaging is implemented through a shared PostgreSQL conversation history: Telegram and Mini App messages use the same conversation, Mini App sends use idempotency keys, and Telegram-authenticated endpoints expose history and unread counts. Mini App refreshes messages and unread counts by polling; this is near-real-time polling, not a push/WebSocket guarantee.
5. Automated frontend unit/e2e tests are not configured. Backend unit and integration tests plus frontend typecheck/build/CI are required for every change; integration tests use `TEST_DATABASE_URL` and must point only to a disposable database.
6. Staff sessions have a 12-hour absolute expiry and a role-sensitive idle timeout: 15 minutes for accounts with the administrator role and 60 minutes for other staff. Mandatory TOTP MFA is implemented, but the encryption key lifecycle, recovery/incident-response procedures, production deployment and independent security testing still require operational review before public deployment.
7. Curators previously could read internal authoring questions, including expected answers, grading criteria and correct-choice metadata, through the administrative questions endpoint. The endpoint now explicitly requires the administrator role; curators must use the assignment-scoped review API.
8. The app relies on the configured reverse proxy/edge to terminate TLS and enforce HTTPS/HSTS. Do not expose the backend directly on a public interface without reviewing proxy-header trust, rate limiting and transport security.

## Mini App security and operational notes

- Telegram Mini App `initData` is HMAC-SHA256 validated, duplicate parameters are rejected, and the initial exchange requires data no older than 10 minutes (with a one-minute future-clock allowance). The exact signed payload is consumed once in Redis. The browser never stores the opaque session token in JavaScript or Web Storage; it is kept only in a random 12-hour server-side cookie (HttpOnly, Secure, SameSite=Strict), and Redis stores only its digest. Every Mini App API request also carries the current `Telegram.WebApp.initData` in `X-Telegram-Init-Data` so the server can verify that the active Telegram account still matches the cookie-bound identity; the raw payload is not persisted.
- Mini App JSON writes reject unknown fields and trailing JSON, and are bounded to 16 KiB. Conversation message text and idempotency keys have additional domain validation.
- Mini App API responses are marked `no-store`; the Nginx frontend marks HTML entry points `no-store` and serves Telegram-compatible CSP frame ancestors. The CSP limits scripts to the local app and Telegram's bridge, images to the same origin/data/blob, and connections to the same origin plus secure WebSockets on the same host.
- The Mini App currently polls for conversation updates (5 seconds while the chat is open; 10 seconds for unread counts elsewhere). This creates periodic authenticated reads and should be load-tested at expected concurrent-user scale. It does not provide push delivery guarantees.
- Mini App requests have shared Redis limits per verified Telegram user: 120 reads/minute, 30 writes/minute, 10 conversation messages/minute, and 5 session exchanges/minute. Mini App write requests also require same-origin checks. These controls do not replace MFA for staff, a reviewed TLS/reverse-proxy deployment, or independent penetration testing.

- CI includes `govulncheck` in symbol-level and package-level modes for Go dependencies, and `npm audit --audit-level=low` against the committed frontend lockfile.
- `web/package-lock.json` is committed; both CI and the frontend image install dependencies with `npm ci`, preserving the integrity-pinned transitive dependency graph.
- The edge workflow builds the hardened runtime/tool images, validates OCI SPDX SBOM and SLSA provenance attestations, and scans the runtime and build images with checksum-verified Trivy.
- GitHub Actions are pinned to full commit SHAs; checkout steps discard persisted credentials. Dependabot checks Go, npm, Docker and GitHub Actions updates weekly.

## Whole-application code review — 2026-11-09

Review scope: Go HTTP handlers, repositories/services, Telegram update handling and message formatting, Mini App/React rendering and requests, DOCX parsing, authentication/authorization, Docker Compose and the Nginx proxy configuration. This was a static review of the repository, not a live penetration test or an assessment of the deployed host.

### Findings and status

- **SQL injection:** no user-controlled SQL construction was found in the repository code inspected. PostgreSQL statements are static SQL with positional parameters; the few statement collections in the authoring repository are hard-coded constants. This is a source-review result, not proof that every query path is vulnerability-free.
- **Command injection:** no shell/process execution path was found in the backend application code inspected.
- **XSS:** no direct innerHTML, dangerouslySetInnerHTML, document.write or eval sink was found in the frontend source inspected. React text interpolation uses its normal escaping; Telegram HTML output uses an HTML-escaping builder for dynamic text. Continue to treat all imported, student and staff-entered text as untrusted and avoid adding raw HTML rendering.
- **Authorization / answer-key disclosure:** the administrative questions endpoint returns expected answers and correct-option metadata. It now explicitly requires the administrator role; curators are denied and must use the assignment-scoped course-review API. A regression test verifies that a curator request is rejected before the authoring service is called.
- **DOCX upload:** the upload is restricted to one .docx, bounded to 8 MiB plus multipart overhead, and ZIP/XML parsing has entry, per-entry, total-uncompressed and extracted-text limits. The parser rejects path traversal, symlinks, encrypted entries, macro indicators and XML directives; it does not extract files to disk.
- **Telegram trust boundary:** callback processing checks that the callback sender matches the private chat, and learning/conversation operations use the authenticated Telegram user/student ID plus repository ownership and assignment checks. Telegram Mini App initData is HMAC-validated, duplicate parameters are rejected, and age is bounded.
- **Request abuse / denial of service:** staff login uses shared Redis limits for source IP (10 failures/5 minutes), IP plus normalized account (5 failures/15 minutes), and normalized account across IPs (20 failures/15 minutes), with concurrency reservations. Nginx applies per-client limits to all API paths, and Mini App routes have shared per-verified-user limits. Arbitrary authenticated staff writes do not yet have a separate per-account application quota; the Nginx limit is per source IP and is not a distributed-DDoS defense. The trusted-proxy IP chain must be verified on the live host.
- **Database privilege boundary — addressed in repository configuration, deployment verification pending:** Compose now keeps the PostgreSQL bootstrap superuser out of the backend container. The backend connects as `bible_runtime` (no superuser, database/role creation or RLS bypass; DML on application tables and usage/select on sequences only). The `bible_migrator` role owns the application database/schema, applies migrations, and has default privileges that grant the runtime role only the required DML/sequence rights. The one-shot `db-roles` service provisions the roles and transfers ownership of existing objects without dropping rows. This still needs to be executed and verified against the actual persistent volume after a backup; repository changes alone do not alter an already-running database.
- **Transport / perimeter:** Compose binds service ports to loopback, which is appropriate for a local single-host deployment, but Nginx and the backend themselves serve HTTP. Public deployment requires a reviewed TLS-terminating reverse proxy with HTTPS/HSTS, restrictive firewall rules, trusted proxy-header handling and no direct public access to the backend or database.
- **Staff authentication:** staff passwords use PBKDF2 and sessions use random opaque tokens with CSRF/Origin checks, a 12-hour absolute expiry, and an idle timeout (15 minutes for administrators, 60 minutes for other staff). Failed login attempts are limited by IP, IP+account, and normalized account across IPs. Mandatory TOTP MFA is implemented with five-minute challenges, current/previous 30-second-step validation, replay-resistant counters, one-use recovery-code hashes, encrypted TOTP seeds, MFA-verified session flags, device replacement, recovery-code reissue and audited administrative reset. See [`docs/staff-mfa.md`](staff-mfa.md) for operational guidance. Deployment and live infrastructure still require production verification.
- **Frontend dependency integrity — addressed in repository:** `web/package-lock.json` is committed, and both CI and the production frontend Docker build use `npm ci`; `npm audit --audit-level=low` checks the locked dependency graph. Dependabot checks npm updates weekly.
- **Vulnerability scanners:** CI runs govulncheck and npm audit. The Stage 2 scan identified GO-2026-6859 in Go 1.27.3; the module toolchain and production build image were upgraded to Go 1.27.4, the fixed release. Verify that the follow-up scan is clean in GitHub Actions. A clean scan only covers known advisories and does not replace source review, runtime hardening or penetration testing.

- **Branch protection / required-check enforcement is not verified.** The connected GitHub integration returned 403 when reading `main` branch protection. The repository rulesets endpoint reports that rulesets require GitHub Pro or a public repository. Treat mandatory CI checks before pushes/merges as unconfirmed; verify this manually in repository Settings and retain a manual release gate until confirmed.

### Production decision

The reviewed code contains several meaningful protections, and no obvious SQL-injection, command-injection or unsafe-HTML sink was identified in the inspected paths. **Do not interpret this as “users cannot hack the app” or as a security certification.** Before exposing the platform publicly, verify PostgreSQL role provisioning on the real persistent volume; deploy and rehearse the already-implemented mandatory staff MFA (stable encryption key, backup, enrollment and recovery); lock frontend dependencies; verify the HTTPS/reverse-proxy trust configuration; add a per-account quota for sensitive staff write operations; and perform an independent authenticated and unauthenticated penetration test against staging.

## Checks still required before production

- Verify the PostgreSQL role split on a backup/staging copy and confirm the backend login cannot create tables, roles or databases.
- Deploy and verify the already-implemented mandatory MFA on staging: configure and separately back up `STAFF_MFA_ENCRYPTION_KEY`, apply migration `000018_staff_mfa`, test first-time TOTP enrollment, normal TOTP login, one-time recovery codes and session invalidation. Do not treat source-code implementation as proof that production secrets or recovery procedures are configured.
- Require successful backend tests, race tests, `go vet`, migration/upgrade tests, `govulncheck`, frontend typecheck/build, `npm audit` and edge-security checks for the exact release commit. On 2026-11-28 these passed for main commit `3a62ee8ac75f0bf91845cc4d354e8cf137964102` (CI run 1204; edge-security run 114).
- Run integration tests only against a disposable PostgreSQL database with all migrations applied. Do not set `TEST_DATABASE_URL` to the developer database.
- Review log access for the one-time bootstrap password. If it was exposed, rotate it.
- Rehearse migration 000005 against a backup/staging copy first. Resolve case-insensitive email duplicates before deploying.
- Complete a separate security review and test the actual deployed TLS/reverse-proxy configuration.


## Stage 3 — mandatory MFA for staff

- Staff password login no longer creates a staff session. It creates a five-minute, single-use MFA challenge; no staff data route is available until the second factor succeeds.
- Every active staff account, including the first administrator and curators, must enroll an authenticator-based TOTP factor on first sign-in. Existing password-only sessions are revoked by migration 000018.
- TOTP seeds are encrypted using AES-256-GCM with the independent `STAFF_MFA_ENCRYPTION_KEY`. Only encrypted seed bytes are stored in PostgreSQL. The key must be a base64-encoded 32-byte value, backed up securely, and kept stable across restarts and deployments.
- TOTP uses six digits and a 30-second period. The accepted counter is stored and must increase monotonically, preventing a successfully used TOTP value from being replayed for another challenge.
- Each enrollment creates ten random one-time recovery codes. Only their SHA-256 digests are stored; a recovery code is atomically consumed when used. Plain codes are returned once and must be saved by the staff member.
- Challenges expire after five minutes and allow at most five failed verification attempts. Challenge tokens are random, stored only as SHA-256 digests, and consumed together with session creation.
- The initial enrollment flow displays a manual authenticator secret and an `otpauth://` URI. QR display is not required: the secret can be entered manually in Aegis, 2FAS, Google Authenticator, or another TOTP-compatible app.

### Deployment requirements and limitations

- Set `STAFF_MFA_ENCRYPTION_KEY` in the deployment secret store and `.env` before starting the new backend. Generate it with `openssl rand -base64 32`; do not commit the generated value.
- Back up this key separately from PostgreSQL. Losing it makes encrypted TOTP seeds unreadable; recovery codes can still authenticate users, but anyone without a remaining recovery code will need a controlled, audited operator-assisted reset. Key rotation is not automated.
- Apply migration `000018_staff_mfa` before starting the new backend. The migration revokes all existing staff sessions; every staff member will sign in again and enroll or verify MFA.
- This is application-level MFA implementation, not a penetration test or certification. Production reverse-proxy, TLS, firewall, backup and recovery controls still require independent verification.

## Stage 3 — Mini App frontend and browser boundary (2026-11-28)

- Reviewed the React Mini App entrypoint, API client, Telegram WebApp bridge usage, staff panel authentication UI, chat rendering and WebSocket client. The app reads signed Telegram.WebApp.initData; it does not rely on initDataUnsafe.
- No direct HTML/script execution sinks were found in the reviewed frontend TypeScript sources (dangerouslySetInnerHTML, raw innerHTML/outerHTML assignment, insertAdjacentHTML, document.write, eval, or new Function). API/user text is rendered through ordinary React text interpolation, which keeps it escaped.
- The Mini App opaque session token is not copied into JavaScript state or Web Storage. It is carried by the scoped HttpOnly cookie. The signed Telegram initData is deliberately sent in a header on Mini App API calls because the backend checks that the current Telegram account matches the cookie-bound identity; removing that header would break the account-switch protection.
- Staff state-changing API calls use the readable double-submit CSRF cookie and X-CSRF-Token; the session cookie itself is HttpOnly. The staff WebSocket handshake checks exact same-origin before accepting the connection, requires an authenticated curator session, applies connection limits and revalidates the session periodically.
- Nginx CSP was tightened: arbitrary HTTPS image origins are no longer permitted, and WebSocket connections are limited to secure WebSockets on the current host. The edge workflow checks the rendered CSP headers on both index.html and miniapp.html, and checks that the Mini App remains embeddable by Telegram without X-Frame-Options.
- CI now includes a frontend source guard against unsafe DOM/script sinks and initDataUnsafe. This is a regression guard, not a browser-based XSS test. The project still has no dedicated frontend unit/e2e browser suite; the production build and Nginx header smoke checks do not replace authenticated browser testing or an independent penetration test.

### Dependencies, supply-chain security and CI/CD hardening (2026-11-28)

- The frontend dependency graph is reproducible: `web/package-lock.json` is committed and CI plus the production image both use `npm ci`.
- The migration CLI build now requires `golang.org/x/crypto v0.59.0` and `golang.org/x/net v0.63.0`, and the Docker build asserts the selected module versions after download. This prevents the previously pinned vulnerable x/crypto v0.55.0 from returning unnoticed.
- Weekly Dependabot update checks cover backend Go modules, frontend npm packages, Dockerfiles/Compose images and GitHub Actions.
- PostgreSQL major-version updates are held for explicit compatibility/migration review. Dependabot's first run proposed 18 → 19; the existing immutable-base policy correctly rejected that unreviewed major change, and the rule now suppresses future PostgreSQL major-update PRs.
- All workflow actions remain full-SHA pinned. Each checkout now sets `persist-credentials: false`; the supply-chain pin checker enforces this policy.
- The edge pipeline builds the hardened images, verifies OCI SPDX SBOM/SLSA provenance attestations, and scans image contents with a checksum-verified Trivy binary. A build must still complete successfully on the exact resulting commit before this stage can be marked CI-green.

## Stage 4 — final regression and CI verification (2026-11-28)

Final source ref checked: `main` at `3a62ee8ac75f0bf91845cc4d354e8cf137964102`.

- **Main CI — run 1204 (`46117875287`) — success.** Both jobs completed successfully. Backend: PostgreSQL role-bootstrap and least-privilege checks, fresh and upgrade migrations (schema v11 to latest), backup/restore test, Go tests, load/failure profiles, race detector across all backend packages, benchmarks, `go vet` and `govulncheck`. The scanner output was `No vulnerabilities found.`
- **Frontend CI — same run 1204 — success.** Dependency audit reported `found 0 vulnerabilities`; TypeScript typecheck, production build and Docker Compose validation passed.
- **Edge security — run 114 (`46117875269`) — success.** The frontend source guard checked 13 TypeScript files and found no prohibited DOM sinks or `initDataUnsafe`; Compose network/host-binding checks, production image builds, Nginx template validation, browser-header smoke checks for the frontend entry point and Mini App, health rate-limit smoke test, and unprivileged read-only frontend image validation all passed.
- These are GitHub Actions results for the exact `main` commit above. They demonstrate that the repository CI gates passed; they do not prove that the live VPS, public TLS reverse proxy, firewall, persistent PostgreSQL volume, Redis configuration or Telegram Mini App deployment has been verified.

### Remaining production risks after code/CI verification

- The frontend lockfile is now committed and used by `npm ci`; the old lockfile gap recorded in this historical section has been closed. The current edge pipeline also generates/validates SBOM and provenance attestations and scans the produced images.
- The application does not yet have dedicated frontend browser unit/E2E tests. The TypeScript guard and Nginx smoke tests are useful regression checks but do not simulate an authenticated Telegram WebView or execute browser-based XSS/CSRF scenarios.
- No independent authenticated/unauthenticated penetration test was run as part of these repository CI workflows.
- The live PostgreSQL persistent-volume role/ownership state, production `STAFF_MFA_ENCRYPTION_KEY` backup and recovery rehearsal, external TLS/proxy/firewall path, and direct-public-port exposure remain deployment checks. CI provisions disposable services and cannot establish the state of the VPS.
- Authenticated staff write routes still lack a separate per-account application quota beyond the edge per-IP limit; review this before scaling or exposing high-risk operations to larger traffic.

### Stage 4 decision

The repository's main CI and edge-security workflows passed on the recorded `main` commit. The four code-audit stages are complete as repository work, with the remaining items above explicitly retained as production blockers or operational validation tasks. This is not a statement that production is deployed, externally penetration-tested, or certified secure.
