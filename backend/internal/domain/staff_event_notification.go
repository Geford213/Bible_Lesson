package domain

// StaffEventNotification is a durable notification addressed to one active staff member.
type StaffEventNotification struct {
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
