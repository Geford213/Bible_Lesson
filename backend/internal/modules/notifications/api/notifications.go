package api

import (
	"context"
	"errors"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/domain"
)

var (
	ErrInvalidInput = errors.New("notifications: invalid input")
	ErrInvalidState = errors.New("notifications: invalid state")
	ErrNotFound     = errors.New("notifications: not found")
	ErrConflict     = errors.New("notifications: conflict")
)

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrInvalidInput):
		return ErrInvalidInput
	case errors.Is(err, domain.ErrInvalidState):
		return ErrInvalidState
	case errors.Is(err, domain.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, domain.ErrConflict):
		return ErrConflict
	default:
		return err
	}
}

// Public DTOs isolate callers from the Notifications Domain model.
type TelegramAccount struct {
	StaffID         int64
	DisplayName     string
	AccountStatus   string
	IsCurator       bool
	IsAdministrator bool
}

type BindingStatus struct {
	Linked           bool    `json:"linked"`
	TelegramUsername *string `json:"telegram_username,omitempty"`
}

type LinkToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Preferences struct {
	RemindersEnabled     bool   `json:"reminders_enabled"`
	NotificationsEnabled bool   `json:"notifications_enabled"`
	Timezone             string `json:"timezone"`
	QuietHoursEnabled    bool   `json:"quiet_hours_enabled"`
	QuietStart           string `json:"quiet_start"`
	QuietEnd             string `json:"quiet_end"`
}

type Notification struct {
	ID                 int64      `json:"id"`
	MessageID          int64      `json:"message_id"`
	ConversationID     int64      `json:"conversation_id"`
	StudentDisplayName string     `json:"student_display_name"`
	Channel            string     `json:"channel"`
	DeliveryStatus     string     `json:"delivery_status"`
	AttemptCount       int        `json:"attempt_count"`
	LastErrorCode      *string    `json:"last_error_code,omitempty"`
	LastErrorAt        *time.Time `json:"last_error_at,omitempty"`
	SentAt             *time.Time `json:"sent_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

type EventDelivery struct {
	ID                            int64
	AttemptCount                  int
	EventType                     string
	RecipientStaffID              int64
	RecipientChatID               int64
	StudentDisplayName            string
	LessonTitle                   string
	CourseTitle                   string
	ConversationID                int64
	MessageType                   string
	MessageText                   string
	Current                       bool
	UnreadMessage                 bool
	UnreadReminderIntervalMinutes int
	IsUnreadReminder              bool
	NotificationsEnabled          bool
	QuietHoursEnabled             bool
	Timezone                      string
	QuietStart                    string
	QuietEnd                      string
}

// Notifications is the public API for staff Telegram linking, preferences and
// durable staff-event delivery. Queue state is exposed only to trusted workers.
type Notifications interface {
	GetBindingStatus(context.Context, int64) (BindingStatus, error)
	IssueLinkToken(context.Context, int64) (LinkToken, error)
	BindTelegramAccount(context.Context, int64, string, string) (TelegramAccount, error)
	FindByTelegramID(context.Context, int64) (TelegramAccount, error)
	RestoreNotifications(context.Context, int64) error
	GetUnreadMessageReminderInterval(context.Context, int64) (int, error)
	SetUnreadMessageReminderInterval(context.Context, int64, int) error
	GetNotificationPreferences(context.Context, int64) (Preferences, error)
	UpdateNotificationPreferences(context.Context, int64, Preferences) error
	ListNotifications(context.Context, int64) ([]Notification, error)
	ClaimDueStaffEventNotification(context.Context, time.Duration) (EventDelivery, error)
	MarkStaffEventNotificationSent(context.Context, int64) error
	DeferStaffEventNotification(context.Context, int64, time.Time) error
	ScheduleStaffEventNotificationRetry(context.Context, int64, string, time.Duration) error
	MarkStaffEventNotificationFailed(context.Context, int64, string) error
	MarkStaffEventNotificationCancelled(context.Context, int64) error
}

type notifications struct {
	service *application.Service
}

func NewNotifications(service *application.Service) Notifications {
	if service == nil {
		return nil
	}
	return &notifications{service: service}
}

func (m *notifications) GetBindingStatus(ctx context.Context, staffID int64) (BindingStatus, error) {
	value, err := m.service.GetBindingStatus(ctx, staffID)
	return BindingStatus{Linked: value.Linked, TelegramUsername: value.TelegramUsername}, mapError(err)
}

func (m *notifications) IssueLinkToken(ctx context.Context, staffID int64) (LinkToken, error) {
	value, err := m.service.IssueLinkToken(ctx, staffID)
	return LinkToken{Token: value.Token, ExpiresAt: value.ExpiresAt}, mapError(err)
}

func (m *notifications) BindTelegramAccount(ctx context.Context, telegramID int64, username, token string) (TelegramAccount, error) {
	value, err := m.service.BindTelegramAccount(ctx, telegramID, username, token)
	return telegramAccountFromDomain(value), mapError(err)
}

func (m *notifications) FindByTelegramID(ctx context.Context, telegramID int64) (TelegramAccount, error) {
	value, err := m.service.FindByTelegramID(ctx, telegramID)
	return telegramAccountFromDomain(value), mapError(err)
}

func (m *notifications) RestoreNotifications(ctx context.Context, staffID int64) error {
	return mapError(m.service.RestoreNotifications(ctx, staffID))
}

func (m *notifications) GetUnreadMessageReminderInterval(ctx context.Context, staffID int64) (int, error) {
	value, err := m.service.GetUnreadMessageReminderInterval(ctx, staffID)
	return value, mapError(err)
}

func (m *notifications) SetUnreadMessageReminderInterval(ctx context.Context, staffID int64, minutes int) error {
	return mapError(m.service.SetUnreadMessageReminderInterval(ctx, staffID, minutes))
}

func (m *notifications) GetNotificationPreferences(ctx context.Context, staffID int64) (Preferences, error) {
	value, err := m.service.GetNotificationPreferences(ctx, staffID)
	return preferencesFromDomain(value), mapError(err)
}

func (m *notifications) UpdateNotificationPreferences(ctx context.Context, staffID int64, preferences Preferences) error {
	return mapError(m.service.UpdateNotificationPreferences(ctx, staffID, domain.Preferences{
		RemindersEnabled:     preferences.RemindersEnabled,
		NotificationsEnabled: preferences.NotificationsEnabled,
		Timezone:             preferences.Timezone,
		QuietHoursEnabled:    preferences.QuietHoursEnabled,
		QuietStart:           preferences.QuietStart,
		QuietEnd:             preferences.QuietEnd,
	}))
}

func (m *notifications) ListNotifications(ctx context.Context, staffID int64) ([]Notification, error) {
	values, err := m.service.ListNotifications(ctx, staffID)
	if err != nil || values == nil {
		return nil, mapError(err)
	}
	result := make([]Notification, 0, len(values))
	for _, value := range values {
		result = append(result, Notification{
			ID: value.ID, MessageID: value.MessageID, ConversationID: value.ConversationID,
			StudentDisplayName: value.StudentDisplayName, Channel: value.Channel,
			DeliveryStatus: value.DeliveryStatus, AttemptCount: value.AttemptCount,
			LastErrorCode: value.LastErrorCode, LastErrorAt: value.LastErrorAt,
			SentAt: value.SentAt, CreatedAt: value.CreatedAt,
		})
	}
	return result, nil
}

func (m *notifications) ClaimDueStaffEventNotification(ctx context.Context, lease time.Duration) (EventDelivery, error) {
	value, err := m.service.ClaimDueStaffEventNotification(ctx, lease)
	return EventDelivery{
		ID: value.ID, AttemptCount: value.AttemptCount, EventType: value.EventType,
		RecipientStaffID: value.RecipientStaffID, RecipientChatID: value.RecipientChatID,
		StudentDisplayName: value.StudentDisplayName, LessonTitle: value.LessonTitle,
		CourseTitle: value.CourseTitle, ConversationID: value.ConversationID,
		MessageType: value.MessageType, MessageText: value.MessageText, Current: value.Current,
		UnreadMessage: value.UnreadMessage, UnreadReminderIntervalMinutes: value.UnreadReminderIntervalMinutes,
		IsUnreadReminder: value.IsUnreadReminder, NotificationsEnabled: value.NotificationsEnabled,
		QuietHoursEnabled: value.QuietHoursEnabled, Timezone: value.Timezone,
		QuietStart: value.QuietStart, QuietEnd: value.QuietEnd,
	}, mapError(err)
}

func (m *notifications) MarkStaffEventNotificationSent(ctx context.Context, id int64) error {
	return mapError(m.service.MarkStaffEventNotificationSent(ctx, id))
}

func (m *notifications) DeferStaffEventNotification(ctx context.Context, id int64, until time.Time) error {
	return mapError(m.service.DeferStaffEventNotification(ctx, id, until))
}

func (m *notifications) ScheduleStaffEventNotificationRetry(ctx context.Context, id int64, code string, delay time.Duration) error {
	return mapError(m.service.ScheduleStaffEventNotificationRetry(ctx, id, code, delay))
}

func (m *notifications) MarkStaffEventNotificationFailed(ctx context.Context, id int64, code string) error {
	return mapError(m.service.MarkStaffEventNotificationFailed(ctx, id, code))
}

func (m *notifications) MarkStaffEventNotificationCancelled(ctx context.Context, id int64) error {
	return mapError(m.service.MarkStaffEventNotificationCancelled(ctx, id))
}

func telegramAccountFromDomain(value domain.TelegramAccount) TelegramAccount {
	return TelegramAccount{
		StaffID: value.StaffID, DisplayName: value.DisplayName, AccountStatus: value.AccountStatus,
		IsCurator: value.IsCurator, IsAdministrator: value.IsAdministrator,
	}
}

func preferencesFromDomain(value domain.Preferences) Preferences {
	return Preferences{
		RemindersEnabled: value.RemindersEnabled, NotificationsEnabled: value.NotificationsEnabled,
		Timezone: value.Timezone, QuietHoursEnabled: value.QuietHoursEnabled,
		QuietStart: value.QuietStart, QuietEnd: value.QuietEnd,
	}
}

var _ Notifications = (*notifications)(nil)
