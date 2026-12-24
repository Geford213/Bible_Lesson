package legacy

import (
	"context"
	"time"

	legacyDomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/ports"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
)

type Store struct {
	Conversations *repository.ConversationRepository
	Deliveries    *repository.ConversationDeliveryRepository
}

func NewStore(conversations *repository.ConversationRepository, deliveries *repository.ConversationDeliveryRepository) *Store {
	return &Store{Conversations: conversations, Deliveries: deliveries}
}

var _ ports.Store = (*Store)(nil)
var _ ports.DeliveryStore = (*Store)(nil)

func (s *Store) GetForStudent(ctx context.Context, id int64) (domain.Conversation, error) {
	v, e := s.Conversations.GetForStudent(ctx, id)
	return mapConversation(v), e
}
func (s *Store) GetOrCreateForStudent(ctx context.Context, id int64) (domain.Conversation, error) {
	v, e := s.Conversations.GetOrCreateForStudent(ctx, id)
	return mapConversation(v), e
}
func (s *Store) GetOrCreateForCurator(ctx context.Context, staffID, studentID int64) (domain.Conversation, error) {
	v, e := s.Conversations.GetOrCreateForCurator(ctx, staffID, studentID)
	return mapConversation(v), e
}
func (s *Store) ListForCurator(ctx context.Context, id int64) ([]domain.Summary, error) {
	values, err := s.Conversations.ListForCurator(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Summary, 0, len(values))
	for _, v := range values {
		item := domain.Summary{ID: v.ID, StudentID: v.StudentID, StudentDisplayName: v.StudentDisplayName, Status: v.Status, UnreadCount: v.UnreadCount, LastActivityAt: v.LastActivityAt}
		if v.LastMessage != nil {
			m := mapMessage(*v.LastMessage)
			item.LastMessage = &m
		}
		out = append(out, item)
	}
	return out, nil
}
func (s *Store) ListMessagesForCurator(ctx context.Context, staffID, conversationID, before int64, limit int) ([]domain.Message, error) {
	values, err := s.Conversations.ListMessagesForCurator(ctx, staffID, conversationID, before, limit)
	return mapMessages(values), err
}
func (s *Store) ListMessagesForStudent(ctx context.Context, studentID, conversationID, before int64, limit int) ([]domain.Message, error) {
	values, err := s.Conversations.ListMessagesForStudent(ctx, studentID, conversationID, before, limit)
	return mapMessages(values), err
}
func (s *Store) CreateStudentMessage(ctx context.Context, p domain.CreateStudentMessageParams) (domain.Message, error) {
	v, e := s.Conversations.CreateStudentMessage(ctx, legacyDomain.CreateStudentConversationMessageParams{StudentID: p.StudentID, TelegramChatID: p.TelegramChatID, TelegramMessageID: p.TelegramMessageID, BodyText: p.BodyText, FirstReminderAfter: p.FirstReminderAfter, SecondReminderAfter: p.SecondReminderAfter, EscalationAfter: p.EscalationAfter})
	return mapMessage(v), e
}
func (s *Store) CreateStudentMiniAppMessage(ctx context.Context, p domain.CreateMiniAppMessageParams) (domain.Message, error) {
	v, e := s.Conversations.CreateStudentMiniAppMessage(ctx, legacyDomain.CreateStudentMiniAppConversationMessageParams{StudentID: p.StudentID, ConversationID: p.ConversationID, ClientMessageID: p.ClientMessageID, BodyText: p.BodyText, FirstReminderAfter: p.FirstReminderAfter, SecondReminderAfter: p.SecondReminderAfter, EscalationAfter: p.EscalationAfter})
	return mapMessage(v), e
}
func (s *Store) SendCuratorMessage(ctx context.Context, staffID, conversationID int64, body string) (domain.Message, error) {
	v, e := s.Conversations.SendCuratorMessage(ctx, staffID, conversationID, body)
	return mapMessage(v), e
}
func (s *Store) MarkReadForCurator(ctx context.Context, staffID, conversationID int64) (int64, error) {
	return s.Conversations.MarkReadForCurator(ctx, staffID, conversationID)
}
func (s *Store) MarkReadForStudent(ctx context.Context, studentID, conversationID int64) (int64, error) {
	return s.Conversations.MarkReadForStudent(ctx, studentID, conversationID)
}
func (s *Store) UnreadCountForCurator(ctx context.Context, id int64) (int64, error) {
	return s.Conversations.UnreadCountForCurator(ctx, id)
}
func (s *Store) UnreadCountForStudent(ctx context.Context, id int64) (int64, error) {
	return s.Conversations.UnreadCountForStudent(ctx, id)
}
func (s *Store) SetStudentChatMode(ctx context.Context, id int64, enabled bool) error {
	return s.Conversations.SetStudentChatMode(ctx, id, enabled)
}
func (s *Store) SetStudentLessonMode(ctx context.Context, id int64, enabled bool) error {
	return s.Conversations.SetStudentLessonMode(ctx, id, enabled)
}
func (s *Store) LeaveStudentInteraction(ctx context.Context, id int64) error {
	return s.Conversations.LeaveStudentInteraction(ctx, id)
}
func (s *Store) IsStudentChatMode(ctx context.Context, id int64) (bool, error) {
	return s.Conversations.IsStudentChatMode(ctx, id)
}

func (s *Store) ClaimDueDelivery(ctx context.Context, lease time.Duration) (domain.Delivery, error) {
	v, e := s.Deliveries.ClaimDueDelivery(ctx, lease)
	return mapDelivery(v), e
}
func (s *Store) MarkDeliverySent(ctx context.Context, id int64) error {
	return s.Deliveries.MarkDeliverySent(ctx, id)
}
func (s *Store) ScheduleDeliveryRetry(ctx context.Context, id int64, code string, delay time.Duration) error {
	return s.Deliveries.ScheduleDeliveryRetry(ctx, id, code, delay)
}
func (s *Store) MarkDeliveryFailed(ctx context.Context, id int64, code string) error {
	return s.Deliveries.MarkDeliveryFailed(ctx, id, code)
}
func (s *Store) CheckCuratorDelivery(ctx context.Context, id, staffID, telegramID int64) (domain.DeliveryAuthorization, error) {
	v, e := s.Deliveries.CheckCuratorDelivery(ctx, id, staffID, telegramID)
	return domain.DeliveryAuthorization{Current: v.Current, NotificationsEnabled: v.NotificationsEnabled, RemindersEnabled: v.RemindersEnabled, QuietHoursEnabled: v.QuietHoursEnabled, UnreadMessage: v.UnreadMessage, UnreadReminderIntervalMinutes: v.UnreadReminderIntervalMinutes, Timezone: v.Timezone, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd}, e
}
func (s *Store) IsCurrentAdminEscalation(ctx context.Context, id, staffID, telegramID int64) (bool, error) {
	return s.Deliveries.IsCurrentAdminEscalation(ctx, id, staffID, telegramID)
}
func (s *Store) DeferDelivery(ctx context.Context, id int64, until time.Time) error {
	return s.Deliveries.DeferDelivery(ctx, id, until)
}
func (s *Store) MarkDeliveryCancelled(ctx context.Context, id int64) error {
	return s.Deliveries.MarkDeliveryCancelled(ctx, id)
}

func mapConversation(v legacyDomain.Conversation) domain.Conversation {
	return domain.Conversation{ID: v.ID, StudentID: v.StudentID, AssignedCuratorStaffID: v.AssignedCuratorStaffID, Status: v.Status, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
func mapMessage(v legacyDomain.ConversationMessage) domain.Message {
	return domain.Message{ID: v.ID, ConversationID: v.ConversationID, SenderParticipantID: v.SenderParticipantID, SenderType: v.SenderType, MessageType: v.MessageType, BodyText: cloneString(v.BodyText), CreatedAt: v.CreatedAt, Replayed: v.Replayed, DeliveryStatus: v.DeliveryStatus, DeliveryErrorCode: cloneString(v.DeliveryErrorCode)}
}
func mapMessages(values []legacyDomain.ConversationMessage) []domain.Message {
	out := make([]domain.Message, 0, len(values))
	for _, v := range values {
		out = append(out, mapMessage(v))
	}
	return out
}
func mapDelivery(v legacyDomain.ConversationDelivery) domain.Delivery {
	return domain.Delivery{ID: v.ID, MessageID: v.MessageID, Channel: v.Channel, RecipientChatID: v.RecipientChatID, RecipientStaffID: v.RecipientStaffID, ConversationID: v.ConversationID, StudentDisplayName: v.StudentDisplayName, MessageSenderDisplayName: v.MessageSenderDisplayName, StudentInLessonMode: v.StudentInLessonMode, BodyText: v.BodyText, AttemptCount: v.AttemptCount, PreparationErrorCode: v.PreparationErrorCode, CuratorDisplayName: v.CuratorDisplayName, WaitedFor: v.WaitedFor, LastCuratorStatus: v.LastCuratorStatus, ReminderEnabled: v.ReminderEnabled, NotificationsEnabled: v.NotificationsEnabled, QuietHoursEnabled: v.QuietHoursEnabled, Timezone: v.Timezone, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd, DeliveryKind: v.DeliveryKind, ResponseWaitID: v.ResponseWaitID, ResponseWaitGeneration: v.ResponseWaitGeneration}
}
func cloneString(v *string) *string {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
