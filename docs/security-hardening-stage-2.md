# Security hardening — Stage 2

This stage adds stronger authentication/session boundaries after the Stage 1 network and request-limit work. The module toolchain and production Go build image are pinned to Go 1.27.4 after the vulnerability scan flagged GO-2026-6859 in Go 1.27.3. Changes are applied in the application repository; they do not configure the production reverse proxy, firewall, Telegram bot, or live Redis instance.

## Staff panel

- Failed-login accounting now has three shared Redis buckets: source IP (10 failures / 5 minutes), IP plus normalized account (5 / 15 minutes), and normalized account across different IPs (20 / 15 minutes). Concurrency reservations are enforced across the same three dimensions.
- Account keys are derived from digests; raw email addresses are not written into Redis keys.
- Administrator sessions expire after 15 minutes without authenticated HTTP activity. Other staff sessions expire after 60 minutes of inactivity. The existing 12-hour absolute session expiry remains.
- Session lookups no longer refresh `last_seen_at`. Only a request that has passed session authentication and, for state-changing methods, Origin/CSRF checks can refresh it. The refresh SQL refuses to revive a session that already crossed its idle timeout.
- The WebSocket conversation channel allows at most 3 simultaneous connections per staff identity and 300 per backend process. Connections are released from the counters when closed.

## Telegram Mini App

- Telegram `initData` must be HMAC-valid, no older than 10 minutes, and not more than one minute in the future.
- The signed payload is exchanged once for a cryptographically random opaque session token. Redis atomically records the initData fingerprint as consumed and stores the server-side session record for 12 hours.
- Redis stores only a SHA-256 digest of the session token as the key. Neither the raw token nor the raw `initData` is persisted.
- The browser never stores the opaque token in JavaScript or Web Storage; it is kept only in an HttpOnly, Secure, SameSite=Strict cookie scoped to `/api/v1/miniapp/`. Mini App API requests also send the current `Telegram.WebApp.initData` in `X-Telegram-Init-Data` so the server can verify that the active Telegram account still matches the cookie-bound identity. The raw payload is not persisted server-side; Redis stores only its fingerprint/digest for replay prevention.
- State-changing Mini App API requests require an exact same-origin check. Fetch Metadata is also checked when the browser supplies it.
- Redis rate limits apply to authenticated Telegram users, with a stricter 5/minute exchange quota.

## Operational behavior and remaining work

- Redis is a security dependency for Mini App session creation, authentication and revocation. When Redis is unavailable, these paths fail closed with HTTP 503; they must not fall back to trusting caller-supplied Telegram IDs.
- The Mini App session has a 12-hour absolute lifetime. When it expires, the user must reopen the app through Telegram so a fresh, signed `initData` can be exchanged.
- WebSocket limits are process-local. If the backend is scaled to multiple replicas, use a shared Redis connection quota before relying on a global limit across replicas.
- Login thresholds and idle periods are initial operating policy; review them using actual traffic and incident data before changing them.
- Stage 2 does not implement MFA, account recovery, a complete staff device/session management UI, or independent penetration testing. Do not interpret these commits as a security certification. Public deployment still requires a reviewed TLS reverse proxy, restrictive firewall policy, deployment verification, MFA for staff, backups and recovery exercises, and a staging penetration test.
