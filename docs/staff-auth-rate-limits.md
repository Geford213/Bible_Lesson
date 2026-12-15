# Staff authentication rate-limit policy

This policy applies to staff password login and second-factor verification. Redis Lua scripts enforce distributed counters and reservations atomically across backend instances. The limiter fails closed when Redis is unavailable.

## Shared source limits

| Scope | Failed attempts | Window | Concurrent reservations |
|---|---:|---:|---:|
| Source IP | 10 | 5 minutes | 4 |
| Source IP + normalized account email | 5 | 15 minutes | 2 |

These limits continue to protect both password and MFA endpoints.

## Password verification

Password failures are tracked in an account-global bucket, separate from TOTP and Recovery Code failures. The counter expires after 15 minutes and applies a bounded progressive delay:

| Failures already recorded | Additional delay |
|---:|---:|
| 5–9 | 1 second |
| 10–14 | 2 seconds |
| 15 or more | 5 seconds |

The password account-global counter does **not** hard-lock the account and does not create an account-wide cooldown. Password attempts remain possible after the delay; IP and IP/account limits continue to apply. The limiter allows at most two account-global password reservations concurrently; excess concurrent requests receive a short retry response and do not extend any failure window.

## MFA verification

TOTP and Recovery Code failures have separate method counters for diagnosis, but both increment the same account-global MFA counter. This shared counter is independent of source IP and challenge token.

- Global MFA threshold: 20 failures in a 15-minute window.
- Progressive delay before the threshold: 1 second after 5 failures, 2 seconds after 10, and 5 seconds after 15.
- At the threshold, the account enters a fixed 15-minute MFA cooldown.
- Rejected attempts during cooldown do not extend its expiration.
- Maximum concurrent account-global MFA reservations: 2.
- A successful full authentication clears password, TOTP, Recovery Code, shared MFA, and account/IP failures; source-IP-wide failures are preserved.

The challenge retains its own five-attempt limit as a secondary control. Read-only challenge-owner lookup remains available after those five attempts, until the challenge expires, so creating a new challenge cannot reset the account-global MFA counter. Unknown, invalid, expired, or consumed challenge tokens are never used as account identities; such requests are constrained by the source-IP bucket only. A storage error while resolving a challenge owner fails closed and does not fall back to an untrusted token-derived identity.

## Operational notes

Failure windows and challenge expiration are time-bounded. MFA cooldowns are created once with SET NX (or the equivalent in-memory deadline) and are not extended by blocked requests. Redis errors on reservation or attempt completion cause authentication to fail closed; the application must not issue a session when rate-limit accounting cannot be completed.
