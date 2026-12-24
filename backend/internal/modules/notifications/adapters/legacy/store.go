package legacy

import (
	"context"
	"time"

	legacyDomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	notifdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/ports"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
)

type Store struct {
	Telegram *repository.StaffTelegramRepository
	Events   *repository.StaffEventNotificationRepository
}

func NewStore(t *repository.StaffTelegramRepository, e *repository.StaffEventNotificationRepository) *Store {
	return &Store{Telegram: t, Events: e}
}

var _ ports.Store = (*Store)(nil)
var _ ports.EventDeliveryStore = (*Store)(nil)

func (s *Store) GetBindingStatus(ctx context.Context, id int64) (notifdomain.BindingStatus, error) {
	v, e := s.Telegram.GetBindingStatus(ctx, id)
	return notifdomain.BindingStatus{Linked: v.Linked, TelegramUsername: cloneString(v.TelegramUsername)}, e
}
func (s *Store) IssueLinkToken(ctx context.Context, id int64, hash [32]byte, expires time.Time) error {
	return s.Telegram.IssueLinkToken(ctx, id, hash, expires)
}
func (s *Store) BindTelegramAccount(ctx context.Context, id int64, username string, hash [32]byte) (notifdomain.TelegramAccount, error) {
	v, e := s.Telegram.BindTelegramAccount(ctx, id, username, hash)
	return mapAccount(v), e
}
func (s *Store) FindByTelegramID(ctx context.Context, id int64) (notifdomain.TelegramAccount, error) {
	v, e := s.Telegram.FindByTelegramID(ctx, id)
	return mapAccount(v), e
}
func (s *Store) RestoreNotifications(ctx context.Context, id int64) error {
	return s.Telegram.RestoreNotifications(ctx, id)
}
func (s *Store) GetUnreadMessageReminderInterval(ctx context.Context, id int64) (int, error) {
	return s.Telegram.GetUnreadMessageReminderInterval(ctx, id)
}
func (s *Store) SetUnreadMessageReminderInterval(ctx context.Context, id int64, n int) error {
	return s.Telegram.SetUnreadMessageReminderInterval(ctx, id, n)
}
func (s *Store) GetNotificationPreferences(ctx context.Context, id int64) (notifdomain.Preferences, error) {
	v, e := s.Telegram.GetNotificationPreferences(ctx, id)
	return notifdomain.Preferences{RemindersEnabled: v.RemindersEnabled, NotificationsEnabled: v.NotificationsEnabled, Timezone: v.Timezone, QuietHoursEnabled: v.QuietHoursEnabled, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd}, e
}
func (s *Store) UpdateNotificationPreferences(ctx context.Context, id int64, p notifdomain.Preferences) error {
	return s.Telegram.UpdateNotificationPreferences(ctx, id, legacyDomain.StaffNotificationPreferences{RemindersEnabled: p.RemindersEnabled, NotificationsEnabled: p.NotificationsEnabled, Timezone: p.Timezone, QuietHoursEnabled: p.QuietHoursEnabled, QuietStart: p.QuietStart, QuietEnd: p.QuietEnd})
}
func (s *Store) ListNotifications(ctx context.Context, id int64, limit int) ([]notifdomain.Notification, error) {
	values, e := s.Telegram.ListNotifications(ctx, id, limit)
	if e != nil {
		return nil, e
	}
	out := make([]notifdomain.Notification, 0, len(values))
	for _, v := range values {
		out = append(out, notifdomain.Notification{ID: v.ID, MessageID: v.MessageID, ConversationID: v.ConversationID, StudentDisplayName: v.StudentDisplayName, Channel: v.Channel, DeliveryStatus: v.DeliveryStatus, AttemptCount: v.AttemptCount, LastErrorCode: cloneString(v.LastErrorCode), LastErrorAt: cloneTime(v.LastErrorAt), SentAt: cloneTime(v.SentAt), CreatedAt: v.CreatedAt})
	}
	return out, nil
}
func (s *Store) ClaimDueStaffEventNotification(ctx context.Context, lease time.Duration) (notifdomain.EventDelivery, error) {
	v, e := s.Events.ClaimDueStaffEventNotification(ctx, lease)
	return notifdomain.EventDelivery{ID: v.ID, AttemptCount: v.AttemptCount, EventType: v.EventType, RecipientStaffID: v.RecipientStaffID, RecipientChatID: v.RecipientChatID, StudentDisplayName: v.StudentDisplayName, LessonTitle: v.LessonTitle, CourseTitle: v.CourseTitle, ConversationID: v.ConversationID, MessageType: v.MessageType, MessageText: v.MessageText, Current: v.Current, UnreadMessage: v.UnreadMessage, UnreadReminderIntervalMinutes: v.UnreadReminderIntervalMinutes, IsUnreadReminder: v.IsUnreadReminder, NotificationsEnabled: v.NotificationsEnabled, QuietHoursEnabled: v.QuietHoursEnabled, Timezone: v.Timezone, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd}, e
}
func (s *Store) MarkStaffEventNotificationSent(ctx context.Context, id int64) error {
	return s.Events.MarkStaffEventNotificationSent(ctx, id)
}
func (s *Store) DeferStaffEventNotification(ctx context.Context, id int64, t time.Time) error {
	return s.Events.DeferStaffEventNotification(ctx, id, t)
}
func (s *Store) ScheduleStaffEventNotificationRetry(ctx context.Context, id int64, code string, delay time.Duration) error {
	return s.Events.ScheduleStaffEventNotificationRetry(ctx, id, code, delay)
}
func (s *Store) MarkStaffEventNotificationFailed(ctx context.Context, id int64, code string) error {
	return s.Events.MarkStaffEventNotificationFailed(ctx, id, code)
}
func (s *Store) MarkStaffEventNotificationCancelled(ctx context.Context, id int64) error {
	return s.Events.MarkStaffEventNotificationCancelled(ctx, id)
}
func mapAccount(v legacyDomain.StaffTelegramAccount) notifdomain.TelegramAccount {
	return notifdomain.TelegramAccount{StaffID: v.StaffID, DisplayName: v.DisplayName, AccountStatus: v.AccountStatus, IsCurator: v.IsCurator, IsAdministrator: v.IsAdministrator}
}
func cloneString(v *string) *string {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
func cloneTime(v *time.Time) *time.Time {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
