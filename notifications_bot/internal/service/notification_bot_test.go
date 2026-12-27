package service

import (
	"context"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

type fakeTelegramAPI struct {
	sentMessages int
}

func (f *fakeTelegramAPI) GetMe(context.Context) (telegram.User, error) { return telegram.User{}, nil }
func (f *fakeTelegramAPI) DeleteWebhook(context.Context) error { return nil }
func (f *fakeTelegramAPI) GetUpdates(context.Context, int64, int) ([]telegram.Update, error) {
	return nil, nil
}
func (f *fakeTelegramAPI) SendMessage(context.Context, int64, string) error {
	f.sentMessages++
	return nil
}
func (f *fakeTelegramAPI) SendMessageWithKeyboard(context.Context, int64, string, *telegram.InlineKeyboardMarkup) (int64, error) {
	f.sentMessages++
	return int64(f.sentMessages), nil
}
func (f *fakeTelegramAPI) EditMessageText(context.Context, int64, int64, string, *telegram.InlineKeyboardMarkup) error {
	return nil
}
func (f *fakeTelegramAPI) AnswerCallbackQuery(context.Context, string, string) error { return nil }

type fakeStaffTelegramAPI struct{}

func (fakeStaffTelegramAPI) BindTelegramAccount(context.Context, int64, string, string) (models.StaffTelegramAccount, error) {
	return models.StaffTelegramAccount{}, nil
}
func (fakeStaffTelegramAPI) FindByTelegramID(context.Context, int64) (models.StaffTelegramAccount, error) {
	return models.StaffTelegramAccount{}, nil
}
func (fakeStaffTelegramAPI) RestoreNotifications(context.Context, int64) error { return nil }

type fakeNotificationSettingsAPI struct{}

func (fakeNotificationSettingsAPI) GetUnreadMessageReminderInterval(context.Context, int64) (int, error) {
	return 60, nil
}
func (fakeNotificationSettingsAPI) SetUnreadMessageReminderInterval(context.Context, int64, int) error {
	return nil
}

type fakeUpdateDeduplicator struct {
	processed bool
	marked    int
}

func (f *fakeUpdateDeduplicator) ClaimUpdate(context.Context, int64) (string, bool, bool, error) {
	if f.processed {
		return "", false, true, nil
	}
	return "lease-token", true, false, nil
}
func (f *fakeUpdateDeduplicator) MarkUpdateProcessed(_ context.Context, _ int64, token string) error {
	if token != "lease-token" {
		return models.ErrConflict
	}
	f.processed = true
	f.marked++
	return nil
}
func (f *fakeUpdateDeduplicator) ReleaseUpdateClaim(context.Context, int64, string) error {
	return nil
}

func TestNotificationBotDoesNotProcessAlreadyCompletedTelegramUpdateTwice(t *testing.T) {
	api := &fakeTelegramAPI{}
	deduplicator := &fakeUpdateDeduplicator{}
	bot := NewNotificationBot(api, fakeStaffTelegramAPI{}, fakeNotificationSettingsAPI{}, deduplicator, nil)
	update := telegram.Update{
		UpdateID: 77,
		Message: &telegram.Message{
			From: &telegram.User{ID: 123},
			Chat: telegram.Chat{ID: 123, Type: "private"},
			Text: "/help",
		},
	}

	if !bot.processUpdate(context.Background(), update) {
		t.Fatal("first update processing failed")
	}
	if !bot.processUpdate(context.Background(), update) {
		t.Fatal("duplicate update should be acknowledged as already processed")
	}
	if api.sentMessages != 1 {
		t.Fatalf("sentMessages = %d, want 1", api.sentMessages)
	}
	if deduplicator.marked != 1 {
		t.Fatalf("processed receipts written = %d, want 1", deduplicator.marked)
	}
}

func TestMessageRateLimiterBoundsBurstAndRateLimitsNotice(t *testing.T) {
	limiter := newMessageRateLimiter()
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	limiter.now = func() time.Time { return now }

	for i := 0; i < messageRateLimitBurst; i++ {
		allowed, _ := limiter.allow(123)
		if !allowed {
			t.Fatalf("message %d in initial burst was rejected", i+1)
		}
	}
	allowed, notify := limiter.allow(123)
	if allowed || !notify {
		t.Fatalf("first over-limit message = allowed %v, notify %v; want false, true", allowed, notify)
	}
	allowed, notify = limiter.allow(123)
	if allowed || notify {
		t.Fatalf("repeated over-limit message = allowed %v, notify %v; want false, false", allowed, notify)
	}
}
