# Tele_arch

Multi-service application layout for the Telegram learning platform.

| Service | Responsibility |
| --- | --- |
| gateway | Stable public HTTP API and transparent routing |
| auth-service | Staff authentication, sessions and MFA |
| user-service | Student/staff profiles, assignments and user operations |
| lessons | Course catalogue, authoring, progress and answer review |
| lessons_bot | Student-facing Telegram bot |
| notifications_bot | Staff Telegram bot and notification delivery |
| importDOCX | Safe DOCX parsing and lesson import orchestration |
| shared | Small transport/runtime primitives shared by binaries |

Each service is an independent Go module and process. The root go.work file supports local development and repository-wide builds.

## Internal HTTP communication

The gateway forwards original requests without rewriting their method, path, query, body or response. It injects X-Internal-Service-Token. Internal endpoints must use shared/pkg/servicehttp.RequireInternalToken and must not be exposed directly to the public edge.

Set the same high-entropy INTERNAL_SERVICE_TOKEN in the gateway and services that expose internal endpoints.

## Health

- GET /health/live — process liveness.
- GET /health/ready — readiness. Until required business dependencies are configured, this intentionally returns 503 not_ready.

## API compatibility

Public routes remain under /api/v1. The gateway is a transparent reverse proxy and does not translate existing request/response DTOs or status codes. Route ownership is explicit in gateway/internal/handlers/proxy.go.

## Migration stages

This commit introduces the service runtime and routing foundation only. Business modules are moved into their owning services in subsequent stages. Database schemas, migrations and bootstrap are intentionally outside this stage.
