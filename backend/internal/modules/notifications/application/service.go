package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/ports"
)

const linkTokenTTL = 10 * time.Minute

type Service struct {
	store  ports.Store
	events ports.EventDeliveryStore
	now    func() time.Time
}

func NewService(store ports.Store, events ports.EventDeliveryStore) *Service {
	return &Service{store: store, events: events, now: time.Now}
}
func (s *Service) GetBindingStatus(ctx context.Context, staffID int64) (domain.BindingStatus, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return domain.BindingStatus{}, domain.ErrInvalidInput
	}
	return s.store.GetBindingStatus(ctx, staffID)
}
func (s *Service) IssueLinkToken(ctx context.Context, staffID int64) (domain.LinkToken, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return domain.LinkToken{}, domain.ErrInvalidInput
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return domain.LinkToken{}, errors.New("не удалось создать код Telegram-привязки")
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := s.currentTime().Add(linkTokenTTL)
	if err := s.store.IssueLinkToken(ctx, staffID, sha256.Sum256([]byte(token)), expires); err != nil {
		return domain.LinkToken{}, err
	}
	return domain.LinkToken{Token: token, ExpiresAt: expires}, nil
}
func (s *Service) BindTelegramAccount(ctx context.Context, telegramID int64, username, token string) (domain.TelegramAccount, error) {
	if s == nil || s.store == nil || telegramID <= 0 || len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return domain.TelegramAccount{}, domain.ErrInvalidInput
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return domain.TelegramAccount{}, domain.ErrInvalidInput
	}
	if len(username) > 64 {
		username = username[:64]
	}
	return s.store.BindTelegramAccount(ctx, telegramID, username, sha256.Sum256([]byte(token)))
}
func (s *Service) FindByTelegramID(ctx context.Context, telegramID int64) (domain.TelegramAccount, error) {
	if s == nil || s.store == nil || telegramID <= 0 {
		return domain.TelegramAccount{}, domain.ErrInvalidInput
	}
	return s.store.FindByTelegramID(ctx, telegramID)
}
func (s *Service) RestoreNotifications(ctx context.Context, staffID int64) error {
	if s == nil || s.store == nil || staffID <= 0 {
		return domain.ErrInvalidInput
	}
	return s.store.RestoreNotifications(ctx, staffID)
}
func validReminderInterval(minutes int) bool {
	switch minutes {
	case 0, 60, 120, 360, 1440:
		return true
	}
	return false
}
func (s *Service) GetUnreadMessageReminderInterval(ctx context.Context, staffID int64) (int, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	return s.store.GetUnreadMessageReminderInterval(ctx, staffID)
}
func (s *Service) SetUnreadMessageReminderInterval(ctx context.Context, staffID int64, minutes int) error {
	if s == nil || s.store == nil || staffID <= 0 || !validReminderInterval(minutes) {
		return domain.ErrInvalidInput
	}
	return s.store.SetUnreadMessageReminderInterval(ctx, staffID, minutes)
}
func (s *Service) GetNotificationPreferences(ctx context.Context, staffID int64) (domain.Preferences, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return domain.Preferences{}, domain.ErrInvalidInput
	}
	return s.store.GetNotificationPreferences(ctx, staffID)
}
func (s *Service) UpdateNotificationPreferences(ctx context.Context, staffID int64, p domain.Preferences) error {
	if s == nil || s.store == nil || staffID <= 0 {
		return domain.ErrInvalidInput
	}
	p.Timezone = strings.TrimSpace(p.Timezone)
	if p.Timezone == "" || len(p.Timezone) > 128 {
		return domain.ErrInvalidInput
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return domain.ErrInvalidInput
	}
	start, err := time.Parse("15:04", p.QuietStart)
	if err != nil {
		return domain.ErrInvalidInput
	}
	end, err := time.Parse("15:04", p.QuietEnd)
	if err != nil || start.Equal(end) {
		return domain.ErrInvalidInput
	}
	return s.store.UpdateNotificationPreferences(ctx, staffID, p)
}
func (s *Service) ListNotifications(ctx context.Context, staffID int64) ([]domain.Notification, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListNotifications(ctx, staffID, 50)
}
func (s *Service) ClaimDueStaffEventNotification(ctx context.Context, lease time.Duration) (domain.EventDelivery, error) {
	if s == nil || s.events == nil {
		return domain.EventDelivery{}, domain.ErrInvalidState
	}
	return s.events.ClaimDueStaffEventNotification(ctx, lease)
}
func (s *Service) MarkStaffEventNotificationSent(ctx context.Context, id int64) error {
	return s.eventCall(id, func(e ports.EventDeliveryStore) error { return e.MarkStaffEventNotificationSent(ctx, id) })
}
func (s *Service) DeferStaffEventNotification(ctx context.Context, id int64, until time.Time) error {
	if until.IsZero() {
		return domain.ErrInvalidInput
	}
	return s.eventCall(id, func(e ports.EventDeliveryStore) error { return e.DeferStaffEventNotification(ctx, id, until) })
}
func (s *Service) ScheduleStaffEventNotificationRetry(ctx context.Context, id int64, code string, delay time.Duration) error {
	if strings.TrimSpace(code) == "" || delay < 0 {
		return domain.ErrInvalidInput
	}
	return s.eventCall(id, func(e ports.EventDeliveryStore) error {
		return e.ScheduleStaffEventNotificationRetry(ctx, id, code, delay)
	})
}
func (s *Service) MarkStaffEventNotificationFailed(ctx context.Context, id int64, code string) error {
	if strings.TrimSpace(code) == "" {
		return domain.ErrInvalidInput
	}
	return s.eventCall(id, func(e ports.EventDeliveryStore) error { return e.MarkStaffEventNotificationFailed(ctx, id, code) })
}
func (s *Service) MarkStaffEventNotificationCancelled(ctx context.Context, id int64) error {
	return s.eventCall(id, func(e ports.EventDeliveryStore) error { return e.MarkStaffEventNotificationCancelled(ctx, id) })
}
func (s *Service) eventCall(id int64, run func(ports.EventDeliveryStore) error) error {
	if s == nil || s.events == nil || id <= 0 {
		return domain.ErrInvalidInput
	}
	return run(s.events)
}
func (s *Service) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}
