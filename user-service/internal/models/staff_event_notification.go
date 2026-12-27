package domain

// StaffEventNotification is a durable notification addressed to one active staff member.
// AttemptCount is monotonically increasing and is used as the outbox fencing token.
type StaffEventNotification struct {
	ID                            int64  `json:"id"`
	AttemptCount                  int    `json:"attempt_count"`
	EventType                     string `json:"event_type"`
	RecipientStaffID              int64  `json:"recipient_staff_id"`
	RecipientChatID               int64  `json:"recipient_chat_id"`
	StudentDisplayName            string `json:"student_display_name"`
	LessonTitle                   string `json:"lesson_title"`
	CourseTitle                   string `json:"course_title"`
	ConversationID                int64  `json:"conversation_id"`
	MessageType                   string `json:"message_type"`
	MessageText                   string `json:"message_text"`
	Current                       bool   `json:"current"`
	UnreadMessage                 bool   `json:"unread_message"`
	UnreadReminderIntervalMinutes int    `json:"unread_reminder_interval_minutes"`
	IsUnreadReminder              bool   `json:"is_unread_reminder"`
	NotificationsEnabled          bool   `json:"notifications_enabled"`
	QuietHoursEnabled             bool   `json:"quiet_hours_enabled"`
	Timezone                      string `json:"timezone"`
	QuietStart                    string `json:"quiet_start"`
	QuietEnd                      string `json:"quiet_end"`
}

// StaffNotificationAuthorization is recomputed immediately before sending.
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
