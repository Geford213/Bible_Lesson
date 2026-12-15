package telegrambot

import (
	"sync"
	"time"
)

const (
	telegramMessageRateLimitBurst             = 20
	telegramMessageRateLimitRefillPerSecond   = 1.0
	telegramMessageRateLimitNoticeInterval   = 30 * time.Second
	telegramMessageRateLimitIdleTTL          = time.Hour
	telegramMessageRateLimitCleanupInterval  = 5 * time.Minute
	telegramMessageRateLimitMaxTrackedUsers  = 10_000
	telegramMessageRateLimitNotice            = "Слишком много сообщений подряд. Подождите немного и продолжайте — ограничение временное."
)

type telegramMessageRateLimitBucket struct {
	tokens            float64
	lastRefill        time.Time
	lastSeen          time.Time
	lastNotification  time.Time
}

// telegramMessageRateLimiter applies a per-Telegram-user token bucket to
// inbound private-chat text messages. Callback queries are not passed here.
type telegramMessageRateLimiter struct {
	mu          sync.Mutex
	users       map[int64]telegramMessageRateLimitBucket
	now         func() time.Time
	lastCleanup time.Time
}

func newTelegramMessageRateLimiter() *telegramMessageRateLimiter {
	return newTelegramMessageRateLimiterWithClock(time.Now)
}

func newTelegramMessageRateLimiterWithClock(now func() time.Time) *telegramMessageRateLimiter {
	if now == nil {
		now = time.Now
	}
	return &telegramMessageRateLimiter{
		users: make(map[int64]telegramMessageRateLimitBucket),
		now:   now,
	}
}

// allow reports whether the message may be processed and whether the caller
// should send the user a rate-limit notice. Notification frequency is bounded
// independently so a spammer cannot turn the warning into an outbound flood.
func (l *telegramMessageRateLimiter) allow(telegramUserID int64) (allowed bool, notify bool) {
	if l == nil || telegramUserID <= 0 {
		return false, false
	}

	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.users == nil {
		l.users = make(map[int64]telegramMessageRateLimitBucket)
	}
	if now.Sub(l.lastCleanup) >= telegramMessageRateLimitCleanupInterval ||
		len(l.users) >= telegramMessageRateLimitMaxTrackedUsers {
		l.cleanupExpiredLocked(now)
		l.lastCleanup = now
	}

	bucket, exists := l.users[telegramUserID]
	if !exists {
		// Avoid unbounded memory growth if an unusually large number of
		// distinct Telegram accounts send messages in a short period.
		if len(l.users) >= telegramMessageRateLimitMaxTrackedUsers {
			return false, false
		}
		bucket = telegramMessageRateLimitBucket{
			tokens:     telegramMessageRateLimitBurst,
			lastRefill: now,
		}
	}

	if elapsed := now.Sub(bucket.lastRefill).Seconds(); elapsed > 0 {
		bucket.tokens += elapsed * telegramMessageRateLimitRefillPerSecond
		if bucket.tokens > telegramMessageRateLimitBurst {
			bucket.tokens = telegramMessageRateLimitBurst
		}
		bucket.lastRefill = now
	}
	bucket.lastSeen = now

	if bucket.tokens >= 1 {
		bucket.tokens--
		l.users[telegramUserID] = bucket
		return true, false
	}

	notify = bucket.lastNotification.IsZero() ||
		now.Sub(bucket.lastNotification) >= telegramMessageRateLimitNoticeInterval
	if notify {
		bucket.lastNotification = now
	}
	l.users[telegramUserID] = bucket
	return false, notify
}

func (l *telegramMessageRateLimiter) cleanupExpiredLocked(now time.Time) {
	for userID, bucket := range l.users {
		if now.Sub(bucket.lastSeen) >= telegramMessageRateLimitIdleTTL {
			delete(l.users, userID)
		}
	}
}

// allowIncomingTextMessage is deliberately separate from callback processing:
// inline buttons remain responsive even when a user has exhausted their
// inbound text-message burst.
func (b *Bot) allowIncomingTextMessage(ctx context.Context, message Message) bool {
	if b.messageRateLimiter == nil || message.From == nil {
		return true
	}
	allowed, notify := b.messageRateLimiter.allow(message.From.ID)
	if allowed {
		return true
	}
	if notify {
		b.logger.Warn("ограничена частота входящих сообщений Telegram",
			"telegram_user_id", message.From.ID,
		)
		b.send(ctx, message.Chat.ID, telegramMessageRateLimitNotice)
	}
	return false
}
