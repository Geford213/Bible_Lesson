package service

import (
	"sync"
	"time"
)

const (
	messageRateLimitBurst           = 3
	messageRateLimitRefillPerSecond = 3.0
	messageRateLimitNoticeInterval  = 30 * time.Second
	messageRateLimitIdleTTL         = time.Hour
	messageRateLimitCleanupInterval = 5 * time.Minute
	messageRateLimitMaxTrackedUsers = 10000
	messageRateLimitNotice          = "Слишком много сообщений подряд. Подождите немного и продолжайте — ограничение временное."
)

type messageBucket struct {
	tokens           float64
	lastRefill       time.Time
	lastSeen         time.Time
	lastNotification time.Time
}

type messageRateLimiter struct {
	mu          sync.Mutex
	users       map[int64]messageBucket
	now         func() time.Time
	lastCleanup time.Time
}

func newMessageRateLimiter() *messageRateLimiter {
	return &messageRateLimiter{users: make(map[int64]messageBucket), now: time.Now}
}

func (l *messageRateLimiter) allow(telegramUserID int64) (bool, bool) {
	if l == nil || telegramUserID <= 0 {
		return false, false
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.users == nil {
		l.users = make(map[int64]messageBucket)
	}
	if now.Sub(l.lastCleanup) >= messageRateLimitCleanupInterval || len(l.users) >= messageRateLimitMaxTrackedUsers {
		for userID, bucket := range l.users {
			if now.Sub(bucket.lastSeen) >= messageRateLimitIdleTTL {
				delete(l.users, userID)
			}
		}
		l.lastCleanup = now
	}
	bucket, exists := l.users[telegramUserID]
	if !exists {
		if len(l.users) >= messageRateLimitMaxTrackedUsers {
			return false, false
		}
		bucket = messageBucket{tokens: messageRateLimitBurst, lastRefill: now}
	}
	if elapsed := now.Sub(bucket.lastRefill).Seconds(); elapsed > 0 {
		bucket.tokens += elapsed * messageRateLimitRefillPerSecond
		if bucket.tokens > messageRateLimitBurst {
			bucket.tokens = messageRateLimitBurst
		}
		bucket.lastRefill = now
	}
	bucket.lastSeen = now
	if bucket.tokens >= 1 {
		bucket.tokens--
		l.users[telegramUserID] = bucket
		return true, false
	}
	notify := bucket.lastNotification.IsZero() || now.Sub(bucket.lastNotification) >= messageRateLimitNoticeInterval
	if notify {
		bucket.lastNotification = now
	}
	l.users[telegramUserID] = bucket
	return false, notify
}
