# TASK 2 — Deployment and Infrastructure Audit

Date: 2026-12-27  
Repository: `Quantum103/Tele_arch`  
Working branch: `audit/task-2-deployment`  
Base commit: `71442a52518959c4cdb877b58fb0e96dba2c81e4`

## Scope

Reviewed the root Compose stack, environment template, all seven Go service Dockerfiles, frontend Dockerfile, Nginx edge template, application configuration loaders for all seven deployable application services, healthcheck helper, deployment README, and container-validation workflow.

## Findings corrected

### 1. Service environment wiring

- **User Service:** its config reads `LESSONS_SERVICE_URL` for the HTTP client used by lesson-referral workflows. Compose did not pass it. Added `http://lessons:8083`.
- **User Service cookie policy:** config reads `COOKIE_SECURE`; it previously depended on an implicit default. Compose now explicitly passes `COOKIE_SECURE=true`.
- **importDOCX:** its config accepts `LESSONS_SERVICE_URL` (with a code default). Compose now passes `http://lessons:8083` explicitly so the service endpoint is visible in the deployment contract.
- **Gateway:** its config accepts trusted proxy CIDRs, and its reverse proxy honors forwarded scheme/client IP only when the immediate peer is trusted. The existing Compose already passed the exact Nginx edge address as `TRUSTED_PROXY_CIDRS=DOCKER_NGINX_IPV4/32`; this was confirmed against the base configuration and retained. The container-validation workflow now asserts that contract so it cannot silently disappear.
- **Lessons:** `LESSONS_PUBLIC_ORIGIN` is required by its config and is security-sensitive for Origin/CSRF validation. Compose previously fell back silently to `https://example.invalid`; it now uses required-variable interpolation and fails configuration when the value is absent/empty. The example env retains a conspicuous example value and now instructs operators to replace it with the real public origin.
- Auth, Lessons, Lessons Bot and Notifications Bot environment names were compared with their config loaders. Their required URLs/tokens/DB names/Redis settings are present in Compose. Lessons' `NOTIFICATIONS_SERVICE_URL` points to User Service because the current `NotificationClient` calls User Service's `/internal/v1/users/notifications/lesson-completed` contract.

### 2. Docker network isolation

The `edge_net` was a normal bridge network. Gateway and Nginx were attached to it, which meant they could receive general outbound connectivity through the ingress network despite the separate `egress_net` convention.

- Marked `edge_net` as `internal: true`.
- Nginx remains the only service with a published host port, bound to `127.0.0.1`.
- Gateway remains attached only to `edge_net` and `services_net`.
- Nginx remains attached only to `edge_net`.
- PostgreSQL/Telegram-capable application services remain attached to `egress_net` where required.
- Redis remains isolated on its own internal network; no host port is published.

Docker's Compose networking documentation describes `internal: true` as removing the external default gateway, while host processes can still access processes on an internal network. The Docker port-publishing documentation confirms that published ports bind to the configured host address. This is consistent with the loopback-only Nginx ingress design; however, the actual host TLS proxy connection still requires deployment validation.

### 3. Go Dockerfiles

All seven Go service Dockerfiles built binaries to paths under `/out` but never created that directory. Added `RUN mkdir -p /out` to each build stage before writing binaries.

Also removed the hard-coded `TARGETARCH=amd64` default and declared BuildKit's `TARGETOS` / `TARGETARCH` arguments without defaults, avoiding an explicit amd64 override when building for another target architecture.

Files:
- `deploy/docker/auth-service.Dockerfile`
- `deploy/docker/user-service.Dockerfile`
- `deploy/docker/lessons.Dockerfile`
- `deploy/docker/lessons-bot.Dockerfile`
- `deploy/docker/notifications-bot.Dockerfile`
- `deploy/docker/importdocx.Dockerfile`
- `deploy/docker/gateway.Dockerfile`

The frontend Dockerfile was inspected separately: it installs the locked npm dependencies, builds the frontend, then copies the output into the unprivileged Nginx image.

### 4. CI and documentation

- Extended `.github/workflows/container-validation.yml` to assert that `edge_net` is internal, User Service and importDOCX receive the Lessons URL, Gateway trusts only the Nginx /32 peer, and Lessons receives the expected public Origin.
- Updated `deploy/README.md` to use the actual service-specific PostgreSQL variables instead of the obsolete generic `DATABASE_URL` description.
- Documented the actual public Origin requirement, HMAC key, Gateway trusted-peer configuration, and host proxy setup.
- Updated the root README's deployment blocker to reflect corrected config wiring and isolation. Updated the WebSocket and forwarded-scheme notes: the static Nginx/Gateway configuration now preserves Upgrade and establishes the trusted forwarding boundary, but runtime end-to-end verification is still outstanding.

## Static deployment consistency matrix

| Component | Config contract | Compose status |
| --- | --- | --- |
| Auth Service | `AUTH_DATABASE_URL`, MFA key, Redis, token, trusted Gateway peer | Wired |
| User Service | DB host/roles/passwords, referral HMAC, Auth URL, Lessons URL, secure cookie, trusted Gateway peer | Missing Lessons URL fixed; explicit cookie policy added |
| Lessons | runtime/system DB URLs, Auth/User/notification URLs, token, public Origin | Origin fallback removed; all configured |
| Lessons Bot | Telegram token, User/Lessons URLs, token, optional Mini App URL | Wired |
| Notifications Bot | Telegram token, User Service URL, conversation API URL, token | Wired |
| importDOCX | Auth/Lessons URLs, Redis, token, trusted Gateway peer | Lessons URL made explicit |
| Gateway | four upstream URLs, token, trusted Nginx CIDR | Trusted Nginx CIDR added |
| Nginx | trusted upstream proxy CIDR, Gateway upstream, published loopback port | Wired |
| Redis | isolated network, AOF, optional password | Wired |

The Compose stack intentionally does not deploy PostgreSQL. Auth, User and Lessons require externally provisioned databases/roles and their service-specific environment variables; a clean Compose deployment is not self-contained until those external dependencies exist.

## CI execution status

The changes caused all three workflows to trigger on `audit/task-2-deployment`:

| Workflow | Run ID | Result |
| --- | ---: | --- |
| Container validation | `52153178554` | failure before any step |
| Go modules | `52153178557` | failure before any step |
| Frontend build | `52153178620` | failure before any step |

GitHub's job API reports `runner_id=0`, an empty runner name, and `steps=[]` for every job. The job-log endpoint returns `BlobNotFound`. Thus the runner never executed the workflow commands; these results do not contain Docker, Compose, Nginx, Go, npm or TypeScript diagnostics.

No successful command execution is claimed for:
- `docker compose config`;
- `docker compose build`;
- live container startup / healthchecks;
- Nginx `nginx -t`;
- per-module Go builds;
- frontend typecheck / production build.

This stage has statically reconciled the files and tightened CI assertions, but runtime validation remains blocked until GitHub Actions assigns a functioning runner (or the same checks are run on a working local Docker/Go/Node environment).

## Remaining deployment caveats

- PostgreSQL provisioning, schema installation, role bootstrap and migrations remain external by design.
- Operators must replace `LESSONS_PUBLIC_ORIGIN=https://example.com` with the exact real public origin and configure a real host TLS reverse proxy.
- Origin/CSRF and WebSocket upgrade must be exercised end-to-end through that proxy.
- The shared HTTP runtime's streaming write-timeout behavior is a separate runtime concern and remains for TASK 6.
- Other inter-service contract and public API issues remain for TASK 3 / TASK 4.

## Status

Deployment configuration audit: **completed statically; fixes committed**.  
Compose/Docker image/Nginx runtime validation: **not completed; CI runner unavailable**.  
Production readiness: **not established**.

The repository's `main` branch was not changed.
