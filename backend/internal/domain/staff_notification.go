package domain

import "time"

type StaffNotificationPreferences struct {
	RemindersEnabled     bool   `json:"reminders_enabled"`
	NotificationsEnabled bool   `json:"notifications_enabled"`
	Timezone             string `json:"timezone"`
	QuietHoursEnabled    bool   `json:"quiet_hours_enabled"`
	QuietStart           string `json:"quiet_start"`
	QuietEnd             string `json:"quiet_end"`
}

type CuratorNotification struct {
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
