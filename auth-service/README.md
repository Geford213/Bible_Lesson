# Auth Service

## Responsibility

The service owns staff authentication and the lifecycle of authenticated staff sessions:

- password hashing and verification;
- password login and password changes;
- MFA challenge creation and verification;
- TOTP enrollment and device rotation;
- MFA recovery-code generation, verification, and rotation;
- session creation, validation, activity refresh, listing, and revocation.

## Extracted application core

The first migration increment copies the production domain and application core from
`Quantum103/Telegramm-Bot` at source commit `320948d0c9c3abd5eca55facce1a64d85a2ce3e6`.

| Target package | Source package |
| --- | --- |
| `internal/auth` | `backend/internal/auth` |
| `internal/domain` | `backend/internal/domain` (authentication types and shared domain errors) |
| `internal/service` | `backend/internal/service` (staff authentication and MFA services) |

The service application layer depends on storage interfaces, not on PostgreSQL or Redis
packages. The interfaces are the boundary for the persistence adapter that will be
migrated in a later database stage.

## Security invariants retained

- Password hashes use PBKDF2-HMAC-SHA256 with the source implementation's work factor.
- Raw session tokens are opaque and generated using cryptographic randomness; only token
  digests are passed to storage.
- Staff authentication requires MFA; a password-only login returns a short-lived MFA
  challenge, not an authenticated session.
- Session validation checks the current staff identity, MFA state, expiry, and role-based
  idle timeout.
- Sensitive MFA secrets are encrypted by the application service using the configured
  32-byte encryption key.
- Recovery codes are represented to persistence as hashes.

## Current migration boundary

This commit contains the authentication domain and application core only. It does **not**
yet connect an HTTP transport, gateway API routes, PostgreSQL/Redis adapters, runtime
configuration, or the Telegram Mini App authentication flow. Until those pieces are
migrated and wired, the service is not ready to serve production authentication requests.

SQL migrations, schema, and database infrastructure are intentionally excluded from this
stage as requested.
