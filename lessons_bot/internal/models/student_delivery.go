package models

import "time"

// StudentDelivery is a durable curator-to-student Telegram delivery leased by User Service.
// It intentionally contains no staff-recipient notification fields.
type StudentDelivery struct {
	ID int64 `json:"id"`
	LeaseToken string `json:"lease_token"`
	ConversationID int64 `json:"conversation_id"`
	RecipientChatID int64 `json:"recipient_chat_id"`
	BodyText string `json:"body_text"`
	MessageSenderDisplayName string `json:"message_sender_display_name"`
	StudentInLessonMode bool `json:"student_in_lesson_mode"`
	PreparationErrorCode string `json:"preparation_error_code"`
	AttemptCount int `json:"attempt_count"`
	CreatedAt time.Time `json:"created_at"`
}


type StudentDeliveryAuthorization struct {
	Current bool `json:"current"`
	RecipientChatID int64 `json:"recipient_chat_id"`
}
