# importDOCX Service

Independent Go service for safe DOCX preview and validated Bible-lesson draft import.

## Public API

- POST /api/v1/staff/admin/import/docx/preview
- POST /api/v1/staff/admin/courses/{courseID}/import/docx

Both endpoints accept multipart/form-data with exactly one document part and a .docx filename. Raw upload size is limited to 8 MiB; the HTTP body additionally permits 64 KiB of multipart framing. Preview returns the original JSON shape with text and Unicode character count. Import validates the complete lesson and asks Lessons Service to save a draft.

## Security

The original DOCX parser is ported without third-party DOCX parsing shortcuts. It keeps bounded in-memory ZIP processing, OOXML/XML validation, complete rejection of external OOXML relationships (including hyperlinks), path traversal checks, extracted-text limits, lesson validation, and Bible-reference parsing. Uploaded archives are not extracted to disk.

Requests require a staff session validated through Auth Service, an MFA-authenticated administrator role, an unexpired session, no forced password change, same-origin POST, CSRF double-submit cookie/header, and the Redis content-write rate limiter. Responses are marked no-store. Only Gateway should expose public routes; this service does not register internal paths.

Auth contract gaps: the importer requires Auth Service's internal session/validate response to include csrf_token_hash as a 32-byte JSON array. It compares SHA-256(X-CSRF-Token) to that digest in constant time and also requires exact constant-time staff_csrf cookie / X-CSRF-Token equality. The current Auth response omits csrf_token_hash, so unsafe requests fail closed with csrf_token_invalid until Auth extends the internal identity response. Auth Service must add that field before the original session-bound CSRF check is operational. Its current validator also returns 401 for sessions without MFA, while the monolith's staff middleware returned 403 `mfa_session_required`; exact status parity requires Auth to expose that distinction. In addition, the Auth Service command at the target base commit constructs its handler with a nil persistence adapter; its validation handler therefore returns unavailable and its readiness remains not-ready until Auth persistence is wired by the Auth migration.

## Internal HTTP dependencies

All service-to-service requests include X-Internal-Service-Token.

- Auth: POST /internal/v1/auth/session/validate, body containing session_token.
- Lessons draft authoring contract expected by this service: POST /internal/v1/lessons/courses/{courseID}/authoring/import-draft. It accepts a typed JSON draft payload with created_by_staff_id set only from the validated Auth identity and must persist it using Lessons AuthoringService in one transaction. It must return HTTP 201 and a lesson response containing positive id, matching course_id, and the imported title.

At the target base commit, Lessons Service does not yet expose this Authoring API. The client fails closed and never reports a successful import when that dependency returns an error. The endpoint must be implemented in Lessons Service in its own migration task; this service deliberately does not access Lessons database tables. The current Lessons process only exposes health endpoints, so its readiness check remains not-ready until the Authoring transport and persistence are wired.

## Configuration

- IMPORTDOCX_HTTP_ADDR (default :8084)
- INTERNAL_SERVICE_TOKEN (required; shared with Gateway/Auth/Lessons)
- AUTH_SERVICE_URL (default http://auth-service:8081)
- LESSONS_SERVICE_URL (default http://lessons:8083)
- REDIS_ADDR (default redis:6379)
- REDIS_PASSWORD, REDIS_DB
- TRUSTED_UPSTREAM_PROXY_CIDR (optional comma-separated CIDR allowlist for the Gateway/Nginx peer; set this in production so untrusted callers cannot spoof X-Forwarded-Proto)

Readiness checks Redis, Auth Service and Lessons Service readiness. The service remains not-ready while any required dependency is unavailable.
