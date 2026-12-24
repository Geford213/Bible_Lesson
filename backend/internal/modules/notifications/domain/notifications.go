package domain

import (
	"errors"
	"time"
)

var (
	ErrInvalidInput = errors.New("notifications: invalid input")
	ErrInvalidState = errors.New("notifications: invalid state")
	ErrNotFound     = errors.New("notifications: not found")
	ErrConflict     = errors.New("notifications: conflict")
)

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
