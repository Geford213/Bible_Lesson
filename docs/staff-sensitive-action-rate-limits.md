# Staff sensitive-action rate limits

Authenticated staff mutations use a Redis-backed token bucket. The limit is shared across backend instances and keyed by the authenticated staff ID, not by a client-supplied identifier. A separate global budget is shared by every action category for that staff account.

| Action category | Initial burst | Refill |
|---|---:|---:|
| All sensitive actions combined | 30 | 1 every 2 seconds |
| Staff password / MFA credential resets | 3 | 1 every 5 minutes |
| Self-service MFA device and recovery-code changes | 5 | 1 every 3 minutes |
| Staff role and account access changes | 10 | 1 per minute |
| Staff account creation | 5 | 1 every 2 minutes |
| Student-curator assignments | 10 | 1 every 30 seconds |
| Session revocation | 10 | 1 per minute |
| Telegram link-token generation | 3 | 1 every 200 seconds |
| Course and lesson draft edits / imports | 20 | 1 every 3 seconds |
| Publishing courses and lesson versions | 5 | 1 every 2 minutes |
| Curator answer reviews | 20 | 1 every 3 seconds |
| Referral-link generation | 3 | 1 every 200 seconds |
| Student label changes | 20 | 1 every 3 seconds |

A rate-limited request receives HTTP 429 and a `Retry-After` header. The limiter does not lock or disable the staff account. Normal read-only panel requests, session status checks, conversation polling, message sending, and logout are not covered by this policy.

The existing login/MFA failed-attempt limiter remains independent. If Redis cannot account for a sensitive action, the request fails closed with HTTP 503; it is never allowed through without rate-limit accounting.
