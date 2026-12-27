package models

import "time"

type Conversation struct {
	ID int64 `json:"id"`
	StudentID int64 `json:"student_id"`
	AssignedCuratorStaffID int64 `json:"assigned_curator_staff_id"`
	Status string `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ConversationMessage is safe to show in the student's Telegram chat.
type ConversationMessage struct {
	ID int64 `json:"id"`
	ConversationID int64 `json:"conversation_id"`
	SenderParticipantID int64 `json:"sender_participant_id"`
	SenderType string `json:"sender_type"`
	MessageType string `json:"message_type"`
	BodyText *string `json:"body_text,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Replayed bool `json:"replayed,omitempty"`
	DeliveryStatus string `json:"delivery_status,omitempty"`
	DeliveryErrorCode *string `json:"delivery_error_code,omitempty"`
}

// CreateStudentConversationMessageParams are populated from a verified Telegram update.
type CreateStudentConversationMessageParams struct {
	StudentID int64
	TelegramChatID int64
	TelegramMessageID int64
	BodyText string
}
