# Notifications Bot integration contract proposal

Status: DRAFT. The User Service in the supplied Tele_arch base commit is a scaffold and contains no implementation for these routes. The conversation persistence owner is also not confirmed in that base. These routes must be reviewed with the User Service owner and Integration Agent before deployment. No direct SQL access or foreign-service Go imports are used by this module.

All internal calls use JSON where a request body is defined and the X-Internal-Service-Token header. All routes under /internal/ must be private and excluded from Gateway public routing. Services must return stable JSON errors, and must not log the service token or Telegram bot token.

## User Service: staff identity, linking, settings and update receipts

- POST /internal/v1/staff/telegram/accounts/lookup
  Request: {"telegram_user_id":123}
  Response: {"staff_id":1,"display_name":"...","account_status":"active","is_curator":true,"is_administrator":false}
  404 means no Telegram binding exists.
- POST /internal/v1/staff/telegram/accounts/bind
  Request: {"telegram_user_id":123,"telegram_username":"name","link_token":"one-time-token"}
  Response: the same staff account object as lookup.
  User Service owns link-token hashing, expiry, one-time consumption, role/account validation and Telegram uniqueness.
- POST /internal/v1/staff/notifications/restore
  Request: {"staff_id":1}
  Response: 204 No Content.
- GET /internal/v1/staff/notifications/{staffID}/unread-reminder-interval
  Response: {"interval_minutes":60}.
- PUT /internal/v1/staff/notifications/{staffID}/unread-reminder-interval
  Request: {"interval_minutes":0|60|120|360|1440}
  Response: 204 No Content.
- POST /internal/v1/telegram/updates/claim
  Request: {"bot_id":"notifications","update_id":123,"worker_id":"...","lease_seconds":90}
  Response: {"claim_token":"opaque","claimed":true,"processed":false}.
  Already completed receipts return processed=true; another active lease returns claimed=false and processed=false.
- POST /internal/v1/telegram/updates/{updateID}/complete
  Request: {"claim_token":"opaque"}
  Response: 204.
- POST /internal/v1/telegram/updates/{updateID}/release
  Request: {"claim_token":"opaque"}
  Response: 204.

Update receipts are keyed by bot ID plus Telegram update ID. Claim acquisition must be atomic, leases must expire, and complete/release compare the exact lease token. Repeating complete after the same claim token has already completed must return success without re-running the business handler. Repeating release for the same token must be a no-op; a stale token must not mutate a newer claim.

## User Service: staff event notification outbox

- POST /internal/v1/staff/notifications/outbox/claim
  Request: {"worker_id":"...","lease_seconds":120}
  Response: {"delivery":{...},"lease_token":"opaque"}, or 204 when no work is due.
  The delivery includes event type, recipient staff ID, student/lesson/course text, unread state, current attempt count and opaque lease metadata.
- POST /internal/v1/staff/notifications/outbox/{deliveryID}/authorize
  Request: {"lease_token":"opaque"}
  Response: current, recipient_chat_id, unread state, reminder interval and fresh notification/quiet-hour settings.
  Must re-check active staff status, current curator/administrator role and assignment, Telegram binding, and unread state immediately before sending.
- POST /internal/v1/staff/notifications/outbox/{deliveryID}/complete
  Request: {"lease_token":"opaque","outcome":"sent|cancelled|deferred","next_attempt_at":"RFC3339 timestamp when deferred"}
  Response: 204.
- POST /internal/v1/staff/notifications/outbox/{deliveryID}/fail
  Request: {"lease_token":"opaque","error_code":"...","permanent":false,"retry_after_seconds":30}
  Response: 204.

The User Service owns the staff-event outbox persistence. Claim must atomically acquire one delivery with a lease; authorization, complete and fail must require the exact unexpired lease token and processing state. Repeating complete/fail with the same lease token and identical terminal outcome must be idempotent and return success; the same token with a conflicting outcome must return 409. A stale or superseded owner receives 409 and cannot change delivery state.

## Conversation persistence owner: staff-facing conversation delivery outbox

Conversation delivery is not automatically attributed to User Service. The service that owns conversation persistence must implement these contracts. The Notifications Bot client uses CONVERSATIONS_SERVICE_BASE_URL.

- POST /internal/v1/conversations/delivery-outbox/claim
  Request: {"worker_id":"...","lease_seconds":120,"channels":["curator_telegram","curator_transfer","curator_reminder_4h","curator_reminder_24h","curator_unread_reminder","admin_escalation"]}
  Response: {"delivery":{...},"lease_token":"opaque"}, or 204 when no work is due.
  The endpoint must never return the student-facing telegram channel to Notifications Bot.
  wait_for_seconds contains the elapsed wait duration as an integer number of seconds.
- POST /internal/v1/conversations/delivery-outbox/{deliveryID}/authorize
  Request: {"lease_token":"opaque"}
  Response: current recipient, current Telegram binding, current role and assignment state, unread state, reminder and quiet-hour preferences.
- POST /internal/v1/conversations/delivery-outbox/{deliveryID}/complete
  Request: {"lease_token":"opaque","outcome":"sent|cancelled|deferred","next_attempt_at":"RFC3339 timestamp when deferred"}
  Response: 204.
- POST /internal/v1/conversations/delivery-outbox/{deliveryID}/fail
  Request: {"lease_token":"opaque","error_code":"...","permanent":false,"retry_after_seconds":30}
  Response: 204.

Conversation owner retains conversation outbox persistence. All state changes are lease-token compare-and-set operations. Repeating complete/fail with the same lease token and identical outcome must be idempotent; conflicting transitions or stale tokens must return 409. Authorization must be repeated after claim and immediately before the Telegram API call. Notifications Bot does not query foreign tables.

## Delivery semantics and operational notes

- Outbox claim must be atomic, leased and safe across parallel processes. Worker transitions are lease-owner-only compare-and-set operations.
- A delivery remains retryable until sent, permanently failed, cancelled or deferred. Telegram 429 uses Telegram retry_after; transient network and server errors use capped exponential backoff; blocked/deactivated recipients and invalid requests are terminal.
- Outbound Telegram calls share a bounded semaphore; default maximum concurrency is one. Inbound staff commands have a per-Telegram-user token bucket.
- Telegram Bot API sendMessage has no idempotency key. If Telegram accepted a send but the result or outbox-complete response was lost, retry may result in a duplicate message. This implementation preserves at-least-once delivery; it cannot truthfully guarantee exactly-once display.
- Deployment must provide NOTIFICATION_TELEGRAM_BOT_TOKEN, INTERNAL_SERVICE_TOKEN, USER_SERVICE_BASE_URL and CONVERSATIONS_SERVICE_BASE_URL. Keep the shared internal token private and do not expose /internal/ routes through Gateway.
