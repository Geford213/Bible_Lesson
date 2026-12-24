package ports

import (
	"context"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/domain"
	"time"
)

type Store interface {
	GetBindingStatus(context.Context, int64) (domain.BindingStatus, error)
	IssueLinkToken(context.Context, int64, [32]byte, time.Time) error
	BindTelegramAccount(context.Context, int64, string, [32]byte) (domain.TelegramAccount, error)
	FindByTelegramID(context.Context, int64) (domain.TelegramAccount, error)
	RestoreNotifications(context.Context, int64) error
	GetUnreadMessageReminderInterval(context.Context, int64) (int, error)
	SetUnreadMessageReminderInterval(context.Context, int64, int) error
	GetNotificationPreferences(context.Context, int64) (domain.Preferences, error)
	UpdateNotificationPreferences(context.Context, int64, domain.Preferences) error
	ListNotifications(context.Context, int64, int) ([]domain.Notification, error)
}
type EventDeliveryStore interface {
	ClaimDueStaffEventNotification(context.Context, time.Duration) (domain.EventDelivery, error)
	MarkStaffEventNotificationSent(context.Context, int64) error
	DeferStaffEventNotification(context.Context, int64, time.Time) error
	ScheduleStaffEventNotificationRetry(context.Context, int64, string, time.Duration) error
	MarkStaffEventNotificationFailed(context.Context, int64, string) error
	MarkStaffEventNotificationCancelled(context.Context, int64) error
}
