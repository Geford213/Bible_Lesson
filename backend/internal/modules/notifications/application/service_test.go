package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/ports"
)

type notificationsStoreFake struct {
	ports.Store
	linkHash    [32]byte
	linkExpiry  time.Time
	preferences domain.Preferences
	reminder    int
}

func (f *notificationsStoreFake) IssueLinkToken(_ context.Context, _ int64, hash [32]byte, expires time.Time) error {
	f.linkHash = hash
	f.linkExpiry = expires
	return nil
}
func (f *notificationsStoreFake) UpdateNotificationPreferences(_ context.Context, _ int64, p domain.Preferences) error {
	f.preferences = p
	return nil
}
func (f *notificationsStoreFake) SetUnreadMessageReminderInterval(_ context.Context, _ int64, n int) error {
	f.reminder = n
	return nil
}

func TestIssueLinkTokenStoresOnlyDigestAndExpiry(t *testing.T) {
	store := &notificationsStoreFake{}
	service := NewService(store, nil)
	fixed := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return fixed }
	token, err := service.IssueLinkToken(context.Background(), 12)
	if err != nil {
		t.Fatal(err)
	}
	if len(token.Token) != 43 || token.ExpiresAt != fixed.Add(linkTokenTTL) {
		t.Fatalf("token result = %+v", token)
	}
	if store.linkHash != sha256.Sum256([]byte(token.Token)) || store.linkExpiry != token.ExpiresAt {
		t.Fatal("repository did not receive only the token digest and expiry")
	}
}

func TestNotificationsValidatePreferencesAndReminderIntervals(t *testing.T) {
	store := &notificationsStoreFake{}
	service := NewService(store, nil)
	prefs := domain.Preferences{Timezone: "UTC", QuietHoursEnabled: true, QuietStart: "22:00", QuietEnd: "08:00", NotificationsEnabled: true}
	if err := service.UpdateNotificationPreferences(context.Background(), 5, prefs); err != nil {
		t.Fatal(err)
	}
	if store.preferences.Timezone != "UTC" {
		t.Fatalf("preferences not delegated: %+v", store.preferences)
	}
	prefs.QuietEnd = prefs.QuietStart
	if err := service.UpdateNotificationPreferences(context.Background(), 5, prefs); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("equal quiet-hours error = %v", err)
	}
	if err := service.SetUnreadMessageReminderInterval(context.Background(), 5, 17); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid interval error = %v", err)
	}
	if err := service.SetUnreadMessageReminderInterval(context.Background(), 5, 120); err != nil || store.reminder != 120 {
		t.Fatalf("valid interval = %d err=%v", store.reminder, err)
	}
}
