package api

import (
	"context"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/domain"
	"time"
)

// Notifications is the public API for staff Telegram linking, preferences and
// durable staff-event delivery. Queue state is exposed only to trusted workers.
type Notifications interface {
	GetBindingStatus(context.Context, int64) (domain.BindingStatus, error)
	IssueLinkToken(context.Context, int64) (domain.LinkToken, error)
	BindTelegramAccount(context.Context, int64, string, string) (domain.TelegramAccount, error)
	FindByTelegramID(context.Context, int64) (domain.TelegramAccount, error)
	RestoreNotifications(context.Context, int64) error
	GetUnreadMessageReminderInterval(context.Context, int64) (int, error)
	SetUnreadMessageReminderInterval(context.Context, int64, int) error
	GetNotificationPreferences(context.Context, int64) (domain.Preferences, error)
	UpdateNotificationPreferences(context.Context, int64, domain.Preferences) error
	ListNotifications(context.Context, int64) ([]domain.Notification, error)
	ClaimDueStaffEventNotification(context.Context, time.Duration) (domain.EventDelivery, error)
	MarkStaffEventNotificationSent(context.Context, int64) error
	DeferStaffEventNotification(context.Context, int64, time.Time) error
	ScheduleStaffEventNotificationRetry(context.Context, int64, string, time.Duration) error
	MarkStaffEventNotificationFailed(context.Context, int64, string) error
	MarkStaffEventNotificationCancelled(context.Context, int64) error
}

func NewNotifications(service *application.Service) Notifications {
	if service == nil {
		return nil
	}
	return service
}

var _ Notifications = (*application.Service)(nil)
