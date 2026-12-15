package telegrambot

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTelegramMessageRateLimiterAllowsBurstAndRefills(t *testing.T) {
	now := time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC)
	limiter := newTelegramMessageRateLimiterWithClock(func() time.Time { return now })

	for i := 0; i < telegramMessageRateLimitBurst; i++ {
		if allowed, notify := limiter.allow(1001); !allowed || notify {
			t.Fatalf("message %d in initial burst: allowed=%v notify=%v", i+1, allowed, notify)
		}
	}
	if allowed, notify := limiter.allow(1001); allowed || !notify {
		t.Fatalf("message after burst: allowed=%v notify=%v, want false/true", allowed, notify)
	}

	now = now.Add(166 * time.Millisecond)
	if allowed, notify := limiter.allow(1001); allowed || notify {
		t.Fatalf("message before one-third second refill: allowed=%v notify=%v, want false/false", allowed, notify)
	}

	now = now.Add(168 * time.Millisecond)
	if allowed, notify := limiter.allow(1001); !allowed || notify {
		t.Fatalf("message after one-third second refill: allowed=%v notify=%v, want true/false", allowed, notify)
	}
}

func TestTelegramMessageRateLimiterIsPerUser(t *testing.T) {
	now := time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC)
	limiter := newTelegramMessageRateLimiterWithClock(func() time.Time { return now })

	for i := 0; i < telegramMessageRateLimitBurst; i++ {
		if allowed, _ := limiter.allow(2001); !allowed {
			t.Fatalf("user 2001 was limited during initial burst at message %d", i+1)
		}
	}
	if allowed, _ := limiter.allow(2001); allowed {
		t.Fatal("user 2001 should be rate-limited after exhausting the burst")
	}
	if allowed, _ := limiter.allow(2002); !allowed {
		t.Fatal("a separate user must have an independent burst")
	}
}

func TestTelegramMessageRateLimiterDoesNotRepeatWarningForEveryRejectedMessage(t *testing.T) {
	now := time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC)
	limiter := newTelegramMessageRateLimiterWithClock(func() time.Time { return now })

	for i := 0; i < telegramMessageRateLimitBurst; i++ {
		limiter.allow(3001)
	}
	if _, notify := limiter.allow(3001); !notify {
		t.Fatal("first rejected message should trigger a notice")
	}
	if _, notify := limiter.allow(3001); notify {
		t.Fatal("consecutive rejected messages should not trigger another notice")
	}

	warnings := 1
	for elapsed := 500 * time.Millisecond; elapsed < telegramMessageRateLimitNoticeInterval; elapsed += 500 * time.Millisecond {
		now = now.Add(500 * time.Millisecond)
		_, notify := limiter.allow(3001)
		if notify {
			warnings++
		}
	}
	if warnings != 1 {
		t.Fatalf("warning count inside the cooldown = %d, want 1", warnings)
	}

	// Keep sending at four messages per second, above the three-per-second
	// refill rate, so the bucket remains empty until the reminder is due.
	reminderSent := false
	for elapsed := 250 * time.Millisecond; elapsed <= telegramMessageRateLimitNoticeInterval; elapsed += 250 * time.Millisecond {
		now = now.Add(250 * time.Millisecond)
		_, notify := limiter.allow(3001)
		if notify {
			reminderSent = true
		}
	}
	if !reminderSent {
		t.Fatal("a persistent flood should be allowed one reminder after the cooldown")
	}
}

func TestTelegramMessageRateLimiterIsSafeUnderConcurrentMessages(t *testing.T) {
	now := time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC)
	limiter := newTelegramMessageRateLimiterWithClock(func() time.Time { return now })

	var allowedCount atomic.Int64
	var rejectedCount atomic.Int64
	var workers sync.WaitGroup
	for i := 0; i < 100; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			allowed, _ := limiter.allow(4001)
			if allowed {
				allowedCount.Add(1)
			} else {
				rejectedCount.Add(1)
			}
		}()
	}
	workers.Wait()

	if got := allowedCount.Load(); got != telegramMessageRateLimitBurst {
		t.Fatalf("allowed concurrent messages = %d, want %d", got, telegramMessageRateLimitBurst)
	}
	if got := rejectedCount.Load(); got != 100-telegramMessageRateLimitBurst {
		t.Fatalf("rejected concurrent messages = %d, want %d", got, 100-telegramMessageRateLimitBurst)
	}
}

func TestTelegramMessageRateLimiterExpiresIdleUsers(t *testing.T) {
	now := time.Date(2026, time.December, 15, 12, 0, 0, 0, time.UTC)
	limiter := newTelegramMessageRateLimiterWithClock(func() time.Time { return now })

	if allowed, _ := limiter.allow(5001); !allowed {
		t.Fatal("first message should be allowed")
	}
	now = now.Add(telegramMessageRateLimitIdleTTL + telegramMessageRateLimitCleanupInterval)
	if allowed, _ := limiter.allow(5002); !allowed {
		t.Fatal("new user should be allowed after old buckets expire")
	}
	limiter.mu.Lock()
	_, oldUserRetained := limiter.users[5001]
	limiter.mu.Unlock()
	if oldUserRetained {
		t.Fatal("idle user bucket was not cleaned up")
	}
}

func TestTelegramBotRateLimitsTextButNotInlineButtonUpdates(t *testing.T) {
	api := &fakeAPI{}
	students := &fakeStudents{}
	catalog, learning := fixture()
	bot := newTestBot(api, students, catalog, learning)
	user := testUser()
	ctx := context.Background()

	if !bot.handleUpdate(ctx, testUpdate(1, "/start", user)) {
		t.Fatal("start update was not processed")
	}
	if len(api.messages) == 0 {
		t.Fatal("start did not create the main menu")
	}
	mainMessageID := api.messages[0].messageID

	// Fast navigation and quiz-button clicks do not consume the text-message quota.
	for i := 0; i < telegramMessageRateLimitBurst*2; i++ {
		callback := testCallback("home:main", user, mainMessageID)
		if !bot.processUpdate(ctx, Update{UpdateID: int64(i + 2), CallbackQuery: &callback}) {
			t.Fatalf("callback update %d was unexpectedly rejected", i+1)
		}
	}

	for i := 0; i < telegramMessageRateLimitBurst-1; i++ {
		if !bot.processUpdate(ctx, testUpdate(int64(100+i), "/help", user)) {
			t.Fatalf("text message %d in remaining burst was not processed", i+1)
		}
	}
	if !bot.processUpdate(ctx, testUpdate(200, "/help", user)) {
		t.Fatal("rate-limited update should be acknowledged instead of retried")
	}

	helpReplies := 0
	rateLimitNotices := 0
	for _, sent := range api.messages {
		if strings.Contains(sent.text, "Этот бот предназначен") {
			helpReplies++
		}
		if sent.text == telegramMessageRateLimitNotice {
			rateLimitNotices++
		}
	}
	if helpReplies != telegramMessageRateLimitBurst-1 {
		t.Fatalf("help replies = %d, want %d; buttons may have consumed the quota", helpReplies, telegramMessageRateLimitBurst-1)
	}
	if rateLimitNotices != 1 {
		t.Fatalf("rate-limit notices = %d, want exactly one", rateLimitNotices)
	}
}
