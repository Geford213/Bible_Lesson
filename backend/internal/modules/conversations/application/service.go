package application

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/ports"
)

const maxMessageRunes = 4000

type ResponseWaitPolicy struct {
	FirstReminderAfter  time.Duration
	SecondReminderAfter time.Duration
	EscalationAfter     time.Duration
}

func DefaultResponseWaitPolicy() ResponseWaitPolicy {
	return ResponseWaitPolicy{FirstReminderAfter: 4 * time.Hour, SecondReminderAfter: 24 * time.Hour, EscalationAfter: 48 * time.Hour}
}

type Service struct {
	store      ports.Store
	deliveries ports.DeliveryStore
	policy     ResponseWaitPolicy
	events     *eventHub
}

func NewService(store ports.Store, deliveries ports.DeliveryStore, policy ResponseWaitPolicy) *Service {
	defaults := DefaultResponseWaitPolicy()
	if policy.FirstReminderAfter <= 0 || policy.SecondReminderAfter <= policy.FirstReminderAfter || policy.EscalationAfter <= policy.SecondReminderAfter {
		policy = defaults
	}
	return &Service{store: store, deliveries: deliveries, policy: policy, events: newEventHub()}
}

func (s *Service) GetForStudent(ctx context.Context, id int64) (domain.Conversation, error) {
	if s == nil || s.store == nil || id <= 0 {
		return domain.Conversation{}, domain.ErrInvalidInput
	}
	return s.store.GetForStudent(ctx, id)
}
func (s *Service) GetOrCreateForStudent(ctx context.Context, id int64) (domain.Conversation, error) {
	if s == nil || s.store == nil || id <= 0 {
		return domain.Conversation{}, domain.ErrInvalidInput
	}
	return s.store.GetOrCreateForStudent(ctx, id)
}
func (s *Service) EnsureForCurator(ctx context.Context, staffID, studentID int64) (domain.Conversation, error) {
	if s == nil || s.store == nil || staffID <= 0 || studentID <= 0 {
		return domain.Conversation{}, domain.ErrInvalidInput
	}
	value, err := s.store.GetOrCreateForCurator(ctx, staffID, studentID)
	if err == nil {
		s.PublishConversationChanged()
	}
	return value, err
}
func (s *Service) ListForCurator(ctx context.Context, id int64) ([]domain.Summary, error) {
	if s == nil || s.store == nil || id <= 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListForCurator(ctx, id)
}
func (s *Service) ListMessagesForCurator(ctx context.Context, staffID, conversationID, before int64, limit int) ([]domain.Message, error) {
	if s == nil || s.store == nil || staffID <= 0 || conversationID <= 0 || before < 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListMessagesForCurator(ctx, staffID, conversationID, before, limit)
}
func (s *Service) ListMessagesForStudent(ctx context.Context, studentID, conversationID, before int64, limit int) ([]domain.Message, error) {
	if s == nil || s.store == nil || studentID <= 0 || conversationID <= 0 || before < 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListMessagesForStudent(ctx, studentID, conversationID, before, limit)
}
func (s *Service) CreateStudentMessage(ctx context.Context, p domain.CreateStudentMessageParams) (domain.Message, error) {
	if s == nil || s.store == nil || p.StudentID <= 0 || p.TelegramChatID <= 0 || p.TelegramMessageID <= 0 {
		return domain.Message{}, domain.ErrInvalidInput
	}
	body := strings.TrimSpace(p.BodyText)
	if body == "" || !utf8.ValidString(body) || utf8.RuneCountInString(body) > maxMessageRunes {
		return domain.Message{}, domain.ErrInvalidInput
	}
	p.BodyText = body
	p.FirstReminderAfter = s.policy.FirstReminderAfter
	p.SecondReminderAfter = s.policy.SecondReminderAfter
	p.EscalationAfter = s.policy.EscalationAfter
	value, err := s.store.CreateStudentMessage(ctx, p)
	if err == nil {
		s.PublishConversationChanged()
	}
	return value, err
}
func (s *Service) CreateStudentMiniAppMessage(ctx context.Context, p domain.CreateMiniAppMessageParams) (domain.Message, error) {
	if s == nil || s.store == nil || p.StudentID <= 0 || p.ConversationID <= 0 || strings.TrimSpace(p.ClientMessageID) == "" || len(p.ClientMessageID) > 128 {
		return domain.Message{}, domain.ErrInvalidInput
	}
	body := strings.TrimSpace(p.BodyText)
	if body == "" || !utf8.ValidString(body) || utf8.RuneCountInString(body) > maxMessageRunes {
		return domain.Message{}, domain.ErrInvalidInput
	}
	p.BodyText = body
	p.ClientMessageID = strings.TrimSpace(p.ClientMessageID)
	p.FirstReminderAfter = s.policy.FirstReminderAfter
	p.SecondReminderAfter = s.policy.SecondReminderAfter
	p.EscalationAfter = s.policy.EscalationAfter
	value, err := s.store.CreateStudentMiniAppMessage(ctx, p)
	if err == nil {
		s.PublishConversationChanged()
	}
	return value, err
}
func (s *Service) SendCuratorMessage(ctx context.Context, staffID, conversationID int64, body string) (domain.Message, error) {
	body = strings.TrimSpace(body)
	if s == nil || s.store == nil || staffID <= 0 || conversationID <= 0 || body == "" || !utf8.ValidString(body) || utf8.RuneCountInString(body) > maxMessageRunes {
		return domain.Message{}, domain.ErrInvalidInput
	}
	value, err := s.store.SendCuratorMessage(ctx, staffID, conversationID, body)
	if err == nil {
		s.PublishConversationChanged()
	}
	return value, err
}
func (s *Service) MarkReadForCurator(ctx context.Context, staffID, conversationID int64) (int64, error) {
	if s == nil || s.store == nil || staffID <= 0 || conversationID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	count, err := s.store.MarkReadForCurator(ctx, staffID, conversationID)
	if err == nil && count > 0 {
		s.PublishConversationChanged()
	}
	return count, err
}
func (s *Service) MarkReadForStudent(ctx context.Context, studentID, conversationID int64) (int64, error) {
	if s == nil || s.store == nil || studentID <= 0 || conversationID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	return s.store.MarkReadForStudent(ctx, studentID, conversationID)
}
func (s *Service) UnreadCountForCurator(ctx context.Context, id int64) (int64, error) {
	if s == nil || s.store == nil || id <= 0 {
		return 0, domain.ErrInvalidInput
	}
	return s.store.UnreadCountForCurator(ctx, id)
}
func (s *Service) UnreadCountForStudent(ctx context.Context, id int64) (int64, error) {
	if s == nil || s.store == nil || id <= 0 {
		return 0, domain.ErrInvalidInput
	}
	return s.store.UnreadCountForStudent(ctx, id)
}
func (s *Service) SetStudentChatMode(ctx context.Context, id int64, enabled bool) error {
	if s == nil || s.store == nil || id <= 0 {
		return domain.ErrInvalidInput
	}
	return s.store.SetStudentChatMode(ctx, id, enabled)
}
func (s *Service) SetStudentLessonMode(ctx context.Context, id int64, enabled bool) error {
	if s == nil || s.store == nil || id <= 0 {
		return domain.ErrInvalidInput
	}
	return s.store.SetStudentLessonMode(ctx, id, enabled)
}
func (s *Service) LeaveStudentInteraction(ctx context.Context, id int64) error {
	if s == nil || s.store == nil || id <= 0 {
		return domain.ErrInvalidInput
	}
	return s.store.LeaveStudentInteraction(ctx, id)
}
func (s *Service) IsStudentChatMode(ctx context.Context, id int64) (bool, error) {
	if s == nil || s.store == nil || id <= 0 {
		return false, domain.ErrInvalidInput
	}
	return s.store.IsStudentChatMode(ctx, id)
}
func (s *Service) ClaimDueDelivery(ctx context.Context, lease time.Duration) (domain.Delivery, error) {
	if s == nil || s.deliveries == nil {
		return domain.Delivery{}, domain.ErrInvalidState
	}
	return s.deliveries.ClaimDueDelivery(ctx, lease)
}
func (s *Service) MarkDeliverySent(ctx context.Context, id int64) error {
	return s.deliveryCall(func(d ports.DeliveryStore) error { return d.MarkDeliverySent(ctx, id) }, id)
}
func (s *Service) ScheduleDeliveryRetry(ctx context.Context, id int64, code string, delay time.Duration) error {
	return s.deliveryCall(func(d ports.DeliveryStore) error { return d.ScheduleDeliveryRetry(ctx, id, code, delay) }, id)
}
func (s *Service) MarkDeliveryFailed(ctx context.Context, id int64, code string) error {
	return s.deliveryCall(func(d ports.DeliveryStore) error { return d.MarkDeliveryFailed(ctx, id, code) }, id)
}
func (s *Service) CheckCuratorDelivery(ctx context.Context, id, staffID, telegramID int64) (domain.DeliveryAuthorization, error) {
	if s == nil || s.deliveries == nil || id <= 0 || staffID <= 0 || telegramID <= 0 {
		return domain.DeliveryAuthorization{}, domain.ErrInvalidInput
	}
	return s.deliveries.CheckCuratorDelivery(ctx, id, staffID, telegramID)
}
func (s *Service) IsCurrentAdminEscalation(ctx context.Context, id, staffID, telegramID int64) (bool, error) {
	if s == nil || s.deliveries == nil || id <= 0 || staffID <= 0 || telegramID <= 0 {
		return false, domain.ErrInvalidInput
	}
	return s.deliveries.IsCurrentAdminEscalation(ctx, id, staffID, telegramID)
}
func (s *Service) DeferDelivery(ctx context.Context, id int64, until time.Time) error {
	if until.IsZero() {
		return domain.ErrInvalidInput
	}
	return s.deliveryCall(func(d ports.DeliveryStore) error { return d.DeferDelivery(ctx, id, until) }, id)
}
func (s *Service) MarkDeliveryCancelled(ctx context.Context, id int64) error {
	return s.deliveryCall(func(d ports.DeliveryStore) error { return d.MarkDeliveryCancelled(ctx, id) }, id)
}
func (s *Service) deliveryCall(run func(ports.DeliveryStore) error, id int64) error {
	if s == nil || s.deliveries == nil || id <= 0 {
		return domain.ErrInvalidInput
	}
	return run(s.deliveries)
}
func (s *Service) PublishConversationChanged() {
	if s != nil && s.events != nil {
		s.events.publish()
	}
}
func (s *Service) SubscribeEvents() (<-chan struct{}, func()) {
	if s == nil || s.events == nil {
		ch := make(chan struct{})
		close(ch)
		return ch, func() {}
	}
	return s.events.subscribe()
}
