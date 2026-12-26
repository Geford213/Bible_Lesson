package api

import (
	"context"
	"errors"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/domain"
)

var (
	ErrInvalidInput = errors.New("conversations: invalid input")
	ErrInvalidState = errors.New("conversations: invalid state")
	ErrNotFound     = errors.New("conversations: not found")
	ErrConflict     = errors.New("conversations: conflict")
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

// DTOs are owned by this package so callers cannot depend on Conversations'
// Domain model. Keep transport-specific compatibility mapping outside Domain.
type Conversation struct {
	ID                     int64     `json:"id"`
	StudentID              int64     `json:"student_id"`
	AssignedCuratorStaffID int64     `json:"assigned_curator_staff_id"`
	Status                 string    `json:"status"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type Message struct {
	ID                  int64     `json:"id"`
	ConversationID      int64     `json:"conversation_id"`
	SenderParticipantID int64     `json:"sender_participant_id"`
	SenderType          string    `json:"sender_type"`
	MessageType         string    `json:"message_type"`
	BodyText            *string   `json:"body_text,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
	Replayed            bool      `json:"replayed,omitempty"`
	DeliveryStatus      string    `json:"delivery_status,omitempty"`
	DeliveryErrorCode   *string   `json:"delivery_error_code,omitempty"`
}

type Summary struct {
	ID                 int64     `json:"id"`
	StudentID          int64     `json:"student_id"`
	StudentDisplayName string    `json:"student_display_name"`
	Status             string    `json:"status"`
	LastMessage        *Message  `json:"last_message,omitempty"`
	UnreadCount        int64     `json:"unread_count"`
	LastActivityAt     time.Time `json:"last_activity_at"`
}

type CreateStudentMessageParams struct {
	StudentID           int64
	TelegramChatID      int64
	TelegramMessageID   int64
	BodyText            string
	FirstReminderAfter  time.Duration
	SecondReminderAfter time.Duration
	EscalationAfter     time.Duration
}

type CreateMiniAppMessageParams struct {
	StudentID           int64
	ConversationID      int64
	ClientMessageID     string
	BodyText            string
	FirstReminderAfter  time.Duration
	SecondReminderAfter time.Duration
	EscalationAfter     time.Duration
}

type Delivery struct {
	ID                       int64
	MessageID                int64
	Channel                  string
	RecipientChatID          int64
	RecipientStaffID         int64
	ConversationID           int64
	StudentDisplayName       string
	MessageSenderDisplayName string
	StudentInLessonMode      bool
	BodyText                 string
	AttemptCount             int
	PreparationErrorCode     string
	CuratorDisplayName       string
	WaitedFor                time.Duration
	LastCuratorStatus        string
	ReminderEnabled          bool
	NotificationsEnabled     bool
	QuietHoursEnabled        bool
	Timezone                 string
	QuietStart               string
	QuietEnd                 string
	DeliveryKind             string
	ResponseWaitID           int64
	ResponseWaitGeneration   int
}

type DeliveryAuthorization struct {
	Current                       bool
	NotificationsEnabled          bool
	RemindersEnabled              bool
	QuietHoursEnabled             bool
	UnreadMessage                 bool
	UnreadReminderIntervalMinutes int
	Timezone                      string
	QuietStart                    string
	QuietEnd                      string
}

// Conversations is the stable cross-module and inbound transport contract.
// Calls preserve the supplied context: persistence adapters join an ambient
// Platform transaction when present and never expose transaction lifecycle APIs.
type Conversations interface {
	GetForStudent(context.Context, int64) (Conversation, error)
	GetOrCreateForStudent(context.Context, int64) (Conversation, error)
	EnsureForCurator(context.Context, int64, int64) (Conversation, error)
	ListForCurator(context.Context, int64) ([]Summary, error)
	ListMessagesForCurator(context.Context, int64, int64, int64, int) ([]Message, error)
	ListMessagesForStudent(context.Context, int64, int64, int64, int) ([]Message, error)
	CreateStudentMessage(context.Context, CreateStudentMessageParams) (Message, error)
	CreateStudentMiniAppMessage(context.Context, CreateMiniAppMessageParams) (Message, error)
	SendCuratorMessage(context.Context, int64, int64, string) (Message, error)
	MarkReadForCurator(context.Context, int64, int64) (int64, error)
	MarkReadForStudent(context.Context, int64, int64) (int64, error)
	UnreadCountForCurator(context.Context, int64) (int64, error)
	UnreadCountForStudent(context.Context, int64) (int64, error)
	SetStudentChatMode(context.Context, int64, bool) error
	SetStudentLessonMode(context.Context, int64, bool) error
	LeaveStudentInteraction(context.Context, int64) error
	IsStudentChatMode(context.Context, int64) (bool, error)
	ClaimDueDelivery(context.Context, time.Duration) (Delivery, error)
	MarkDeliverySent(context.Context, int64) error
	ScheduleDeliveryRetry(context.Context, int64, string, time.Duration) error
	MarkDeliveryFailed(context.Context, int64, string) error
	CheckCuratorDelivery(context.Context, int64, int64, int64) (DeliveryAuthorization, error)
	IsCurrentAdminEscalation(context.Context, int64, int64, int64) (bool, error)
	DeferDelivery(context.Context, int64, time.Time) error
	MarkDeliveryCancelled(context.Context, int64) error
	PublishConversationChanged()
	SubscribeEvents() (<-chan struct{}, func())
}

type conversations struct {
	service *application.Service
}

func NewConversations(service *application.Service) Conversations {
	if service == nil {
		return nil
	}
	return &conversations{service: service}
}

func (m *conversations) GetForStudent(ctx context.Context, id int64) (Conversation, error) {
	value, err := m.service.GetForStudent(ctx, id)
	return conversationFromDomain(value), mapError(err)
}

func (m *conversations) GetOrCreateForStudent(ctx context.Context, id int64) (Conversation, error) {
	value, err := m.service.GetOrCreateForStudent(ctx, id)
	return conversationFromDomain(value), mapError(err)
}

func (m *conversations) EnsureForCurator(ctx context.Context, staffID, studentID int64) (Conversation, error) {
	value, err := m.service.EnsureForCurator(ctx, staffID, studentID)
	return conversationFromDomain(value), mapError(err)
}

func (m *conversations) ListForCurator(ctx context.Context, id int64) ([]Summary, error) {
	values, err := m.service.ListForCurator(ctx, id)
	if err != nil || values == nil {
		return nil, mapError(err)
	}
	result := make([]Summary, 0, len(values))
	for _, value := range values {
		result = append(result, summaryFromDomain(value))
	}
	return result, nil
}

func (m *conversations) ListMessagesForCurator(ctx context.Context, staffID, conversationID, before int64, limit int) ([]Message, error) {
	values, err := m.service.ListMessagesForCurator(ctx, staffID, conversationID, before, limit)
	return messagesFromDomain(values), mapError(err)
}

func (m *conversations) ListMessagesForStudent(ctx context.Context, studentID, conversationID, before int64, limit int) ([]Message, error) {
	values, err := m.service.ListMessagesForStudent(ctx, studentID, conversationID, before, limit)
	return messagesFromDomain(values), mapError(err)
}

func (m *conversations) CreateStudentMessage(ctx context.Context, params CreateStudentMessageParams) (Message, error) {
	value, err := m.service.CreateStudentMessage(ctx, domain.CreateStudentMessageParams{
		StudentID: params.StudentID, TelegramChatID: params.TelegramChatID,
		TelegramMessageID: params.TelegramMessageID, BodyText: params.BodyText,
		FirstReminderAfter: params.FirstReminderAfter, SecondReminderAfter: params.SecondReminderAfter,
		EscalationAfter: params.EscalationAfter,
	})
	return messageFromDomain(value), mapError(err)
}

func (m *conversations) CreateStudentMiniAppMessage(ctx context.Context, params CreateMiniAppMessageParams) (Message, error) {
	value, err := m.service.CreateStudentMiniAppMessage(ctx, domain.CreateMiniAppMessageParams{
		StudentID: params.StudentID, ConversationID: params.ConversationID,
		ClientMessageID: params.ClientMessageID, BodyText: params.BodyText,
		FirstReminderAfter: params.FirstReminderAfter, SecondReminderAfter: params.SecondReminderAfter,
		EscalationAfter: params.EscalationAfter,
	})
	return messageFromDomain(value), mapError(err)
}

func (m *conversations) SendCuratorMessage(ctx context.Context, staffID, conversationID int64, body string) (Message, error) {
	value, err := m.service.SendCuratorMessage(ctx, staffID, conversationID, body)
	return messageFromDomain(value), mapError(err)
}

func (m *conversations) MarkReadForCurator(ctx context.Context, staffID, conversationID int64) (int64, error) {
	value, err := m.service.MarkReadForCurator(ctx, staffID, conversationID)
	return value, mapError(err)
}

func (m *conversations) MarkReadForStudent(ctx context.Context, studentID, conversationID int64) (int64, error) {
	value, err := m.service.MarkReadForStudent(ctx, studentID, conversationID)
	return value, mapError(err)
}

func (m *conversations) UnreadCountForCurator(ctx context.Context, id int64) (int64, error) {
	value, err := m.service.UnreadCountForCurator(ctx, id)
	return value, mapError(err)
}

func (m *conversations) UnreadCountForStudent(ctx context.Context, id int64) (int64, error) {
	value, err := m.service.UnreadCountForStudent(ctx, id)
	return value, mapError(err)
}

func (m *conversations) SetStudentChatMode(ctx context.Context, id int64, enabled bool) error {
	return mapError(m.service.SetStudentChatMode(ctx, id, enabled))
}

func (m *conversations) SetStudentLessonMode(ctx context.Context, id int64, enabled bool) error {
	return mapError(m.service.SetStudentLessonMode(ctx, id, enabled))
}

func (m *conversations) LeaveStudentInteraction(ctx context.Context, id int64) error {
	return mapError(m.service.LeaveStudentInteraction(ctx, id))
}

func (m *conversations) IsStudentChatMode(ctx context.Context, id int64) (bool, error) {
	value, err := m.service.IsStudentChatMode(ctx, id)
	return value, mapError(err)
}

func (m *conversations) ClaimDueDelivery(ctx context.Context, lease time.Duration) (Delivery, error) {
	value, err := m.service.ClaimDueDelivery(ctx, lease)
	return deliveryFromDomain(value), mapError(err)
}

func (m *conversations) MarkDeliverySent(ctx context.Context, id int64) error {
	return mapError(m.service.MarkDeliverySent(ctx, id))
}

func (m *conversations) ScheduleDeliveryRetry(ctx context.Context, id int64, code string, delay time.Duration) error {
	return mapError(m.service.ScheduleDeliveryRetry(ctx, id, code, delay))
}

func (m *conversations) MarkDeliveryFailed(ctx context.Context, id int64, code string) error {
	return mapError(m.service.MarkDeliveryFailed(ctx, id, code))
}

func (m *conversations) CheckCuratorDelivery(ctx context.Context, id, staffID, telegramID int64) (DeliveryAuthorization, error) {
	value, err := m.service.CheckCuratorDelivery(ctx, id, staffID, telegramID)
	return DeliveryAuthorization{
		Current: value.Current, NotificationsEnabled: value.NotificationsEnabled,
		RemindersEnabled: value.RemindersEnabled, QuietHoursEnabled: value.QuietHoursEnabled,
		UnreadMessage: value.UnreadMessage, UnreadReminderIntervalMinutes: value.UnreadReminderIntervalMinutes,
		Timezone: value.Timezone, QuietStart: value.QuietStart, QuietEnd: value.QuietEnd,
	}, mapError(err)
}

func (m *conversations) IsCurrentAdminEscalation(ctx context.Context, id, staffID, telegramID int64) (bool, error) {
	value, err := m.service.IsCurrentAdminEscalation(ctx, id, staffID, telegramID)
	return value, mapError(err)
}

func (m *conversations) DeferDelivery(ctx context.Context, id int64, until time.Time) error {
	return mapError(m.service.DeferDelivery(ctx, id, until))
}

func (m *conversations) MarkDeliveryCancelled(ctx context.Context, id int64) error {
	return mapError(m.service.MarkDeliveryCancelled(ctx, id))
}

func (m *conversations) PublishConversationChanged() {
	m.service.PublishConversationChanged()
}

func (m *conversations) SubscribeEvents() (<-chan struct{}, func()) {
	return m.service.SubscribeEvents()
}

func conversationFromDomain(value domain.Conversation) Conversation {
	return Conversation{
		ID: value.ID, StudentID: value.StudentID, AssignedCuratorStaffID: value.AssignedCuratorStaffID,
		Status: value.Status, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt,
	}
}

func messageFromDomain(value domain.Message) Message {
	return Message{
		ID: value.ID, ConversationID: value.ConversationID, SenderParticipantID: value.SenderParticipantID,
		SenderType: value.SenderType, MessageType: value.MessageType, BodyText: value.BodyText,
		CreatedAt: value.CreatedAt, Replayed: value.Replayed, DeliveryStatus: value.DeliveryStatus,
		DeliveryErrorCode: value.DeliveryErrorCode,
	}
}

func messagesFromDomain(values []domain.Message) []Message {
	if values == nil {
		return nil
	}
	result := make([]Message, 0, len(values))
	for _, value := range values {
		result = append(result, messageFromDomain(value))
	}
	return result
}

func summaryFromDomain(value domain.Summary) Summary {
	result := Summary{
		ID: value.ID, StudentID: value.StudentID, StudentDisplayName: value.StudentDisplayName,
		Status: value.Status, UnreadCount: value.UnreadCount, LastActivityAt: value.LastActivityAt,
	}
	if value.LastMessage != nil {
		message := messageFromDomain(*value.LastMessage)
		result.LastMessage = &message
	}
	return result
}

func deliveryFromDomain(value domain.Delivery) Delivery {
	return Delivery{
		ID: value.ID, MessageID: value.MessageID, Channel: value.Channel,
		RecipientChatID: value.RecipientChatID, RecipientStaffID: value.RecipientStaffID,
		ConversationID: value.ConversationID, StudentDisplayName: value.StudentDisplayName,
		MessageSenderDisplayName: value.MessageSenderDisplayName, StudentInLessonMode: value.StudentInLessonMode,
		BodyText: value.BodyText, AttemptCount: value.AttemptCount, PreparationErrorCode: value.PreparationErrorCode,
		CuratorDisplayName: value.CuratorDisplayName, WaitedFor: value.WaitedFor,
		LastCuratorStatus: value.LastCuratorStatus, ReminderEnabled: value.ReminderEnabled,
		NotificationsEnabled: value.NotificationsEnabled, QuietHoursEnabled: value.QuietHoursEnabled,
		Timezone: value.Timezone, QuietStart: value.QuietStart, QuietEnd: value.QuietEnd,
		DeliveryKind: value.DeliveryKind, ResponseWaitID: value.ResponseWaitID,
		ResponseWaitGeneration: value.ResponseWaitGeneration,
	}
}

var _ Conversations = (*conversations)(nil)
