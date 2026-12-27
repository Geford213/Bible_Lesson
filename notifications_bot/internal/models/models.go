package models

import (
	"errors"
	"time"
)

var (
	ErrNotFound          = errors.New("resource not found")
	ErrConflict          = errors.New("resource conflict")
	ErrInvalidInput      = errors.New("invalid input")
	ErrInvalidState      = errors.New("invalid state")
	ErrRateLimited       = errors.New("rate limited")
	ErrUnauthorized      = errors.New("internal service authorization failed")
	ErrServiceUnavailable = errors.New("user service unavailable")
)

type StaffTelegramAccount struct {
	StaffID         int64  `json:"staff_id"`
	DisplayName     string `json:"display_name"`
	AccountStatus   string `json:"account_status"`
	IsCurator       bool   `json:"is_curator"`
	IsAdministrator bool   `json:"is_administrator"`
}

func (a StaffTelegramAccount) HasStaffRole() bool {
	return a.IsCurator || a.IsAdministrator
}

type StaffEventNotification struct {
	ID                            int64     `json:"id"`
	LeaseToken                    string    `json:"lease_token"`
	AttemptCount                  int       `json:"attempt_count"`
	EventType                     string    `json:"event_type"`
	RecipientStaffID              int64     `json:"recipient_staff_id"`
	RecipientChatID               int64     `json:"recipient_chat_id"`
	StudentDisplayName            string    `json:"student_display_name"`
	LessonTitle                   string    `json:"lesson_title"`
	CourseTitle                   string    `json:"course_title"`
	ConversationID                int64     `json:"conversation_id"`
	MessageType                   string    `json:"message_type"`
	MessageText                   string    `json:"message_text"`
	Current                       bool      `json:"current"`
	UnreadMessage                 bool      `json:"unread_message"`
	UnreadReminderIntervalMinutes int       `json:"unread_reminder_interval_minutes"`
	IsUnreadReminder              bool      `json:"is_unread_reminder"`
	NotificationsEnabled          bool      `json:"notifications_enabled"`
	QuietHoursEnabled             bool      `json:"quiet_hours_enabled"`
	Timezone                      string    `json:"timezone"`
	QuietStart                    string    `json:"quiet_start"`
	QuietEnd                      string    `json:"quiet_end"`
}

type StaffNotificationAuthorization struct {
	Current                       bool   `json:"current"`
	RecipientChatID               int64  `json:"recipient_chat_id"`
	UnreadMessage                 bool   `json:"unread_message"`
	UnreadReminderIntervalMinutes int    `json:"unread_reminder_interval_minutes"`
	NotificationsEnabled          bool   `json:"notifications_enabled"`
	QuietHoursEnabled             bool   `json:"quiet_hours_enabled"`
	Timezone                      string `json:"timezone"`
	QuietStart                    string `json:"quiet_start"`
	QuietEnd                      string `json:"quiet_end"`
}

type ConversationDelivery struct {
	ID                       int64         `json:"id"`
	LeaseToken               string        `json:"lease_token"`
	MessageID                int64         `json:"message_id"`
	Channel                  string        `json:"channel"`
	RecipientChatID          int64         `json:"recipient_chat_id"`
	RecipientStaffID         int64         `json:"recipient_staff_id"`
	ConversationID           int64         `json:"conversation_id"`
	StudentDisplayName       string        `json:"student_display_name"`
	MessageSenderDisplayName string        `json:"message_sender_display_name"`
	StudentInLessonMode      bool          `json:"student_in_lesson_mode"`
	BodyText                 string        `json:"body_text"`
	AttemptCount             int           `json:"attempt_count"`
	PreparationErrorCode     string        `json:"preparation_error_code"`
	CuratorDisplayName       string        `json:"curator_display_name"`
	WaitedFor                 time.Duration `json:"waited_for"`
	LastCuratorStatus        string        `json:"last_curator_status"`
	ReminderEnabled          bool          `json:"reminder_enabled"`
	NotificationsEnabled     bool          `json:"notifications_enabled"`
	QuietHoursEnabled        bool          `json:"quiet_hours_enabled"`
	Timezone                 string        `json:"timezone"`
	QuietStart               string        `json:"quiet_start"`
	QuietEnd                 string        `json:"quiet_end"`
}

type DeliveryAuthorization struct {
	Current                       bool   `json:"current"`
	RecipientChatID               int64  `json:"recipient_chat_id"`
	NotificationsEnabled          bool   `json:"notifications_enabled"`
	RemindersEnabled              bool   `json:"reminders_enabled"`
	QuietHoursEnabled             bool   `json:"quiet_hours_enabled"`
	UnreadMessage                 bool   `json:"unread_message"`
	UnreadReminderIntervalMinutes int    `json:"unread_reminder_interval_minutes"`
	Timezone                      string `json:"timezone"`
	QuietStart                    string `json:"quiet_start"`
	QuietEnd                      string `json:"quiet_end"`
}
