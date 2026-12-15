# Telegram bot message rate limits

The bot applies a per-user token bucket to non-empty text messages received in private chats:

- Initial burst: 3 messages.
- Refill: 3 messages per second (one token every 333 milliseconds), up to the burst capacity.
- User-facing warning: at most once every 30 seconds while the user remains over the limit.
- Idle limiter entries are removed after one hour; the in-memory registry is capped at 10,000 users.

A rejected message update is acknowledged by the polling loop and skipped. This prevents Telegram from repeatedly delivering the same rejected update because of an unchanged polling offset.

The limiter applies only to inbound private-chat text messages. It does **not** apply to Telegram inline-button callbacks, including quiz answers and navigation between the course sections, and it does not change Mini App HTTP/API rate limits. Fast button navigation therefore cannot consume the text-message allowance.
