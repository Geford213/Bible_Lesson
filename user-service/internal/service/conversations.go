package service

import (
	"context"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
)

const maxConversationMessageRunes = 4000

type ConversationStore interface {
	GetOrCreateForStudent(context.Context, int64) (domain.Conversation, error)
	ListForCurator(context.Context, int64) ([]domain.ConversationSummary, error)
	ListMessagesForCurator(context.Context, int64, int64, int64, int) ([]domain.ConversationMessage, error)
	ListMessagesForStudent(context.Context, int64, int64, int64, int) ([]domain.ConversationMessage, error)
	CreateStudentMessage(context.Context, domain.CreateStudentConversationMessageParams) (domain.ConversationMessage, error)
	SendCuratorMessage(context.Context, int64, int64, string) (domain.ConversationMessage, error)
	MarkReadForCurator(context.Context, int64, int64) (int64, error)
	MarkReadForStudent(context.Context, int64, int64) (int64, error)
	UnreadCountForCurator(context.Context, int64) (int64, error)
	UnreadCountForStudent(context.Context, int64) (int64, error)
	SetStudentChatMode(context.Context, int64, bool) error
	SetStudentLessonMode(context.Context, int64, bool) error
	IsStudentChatMode(context.Context, int64) (bool, error)
}

// ConversationEventPublisher announces persisted changes that should refresh curator dialogs.
type ConversationEventPublisher interface {
	PublishConversationChanged()
}

type ResponseWaitPolicy struct {
	FirstReminderAfter  time.Duration
	SecondReminderAfter time.Duration
	EscalationAfter     time.Duration
}

func DefaultResponseWaitPolicy() ResponseWaitPolicy {
	return ResponseWaitPolicy{
		FirstReminderAfter:  4 * time.Hour,
		SecondReminderAfter: 24 * time.Hour,
		EscalationAfter:     48 * time.Hour,
	}
}

type ConversationService struct {
	store  ConversationStore
	policy ResponseWaitPolicy
	events *conversationEventHub
}

func NewConversationService(store ConversationStore) *ConversationService {
	return NewConversationServiceWithPolicy(store, DefaultResponseWaitPolicy())
}

func NewConversationServiceWithPolicy(store ConversationStore, policy ResponseWaitPolicy) *ConversationService {
	defaults := DefaultResponseWaitPolicy()
	if policy.FirstReminderAfter <= 0 ||
		policy.SecondReminderAfter <= policy.FirstReminderAfter ||
		policy.EscalationAfter <= policy.SecondReminderAfter {
		policy = defaults
	}
	return &ConversationService{store: store, policy: policy, events: newConversationEventHub()}
}

// GetForStudent читает существующий диалог без его создания.
func (s *ConversationService) GetForStudent(ctx context.Context, studentID int64) (domain.Conversation, error) {
	if studentID <= 0 {
		return domain.Conversation{}, domain.ErrInvalidInput
	}
	reader, ok := s.store.(interface {
		GetForStudent(context.Context, int64) (domain.Conversation, error)
	})
	if !ok {
		return domain.Conversation{}, domain.ErrInvalidState
	}
	return reader.GetForStudent(ctx, studentID)
}

func (s *ConversationService) GetOrCreateForStudent(ctx context.Context, studentID int64) (domain.Conversation, error) {
	if studentID <= 0 {
		return domain.Conversation{}, domain.ErrInvalidInput
	}
	return s.store.GetOrCreateForStudent(ctx, studentID)
}

// EnsureForCurator returns the conversation for a student assigned to this
// curator, creating it when an older assignment predates conversation creation.
func (s *ConversationService) EnsureForCurator(ctx context.Context, curatorStaffID, studentID int64) (domain.Conversation, error) {
	if curatorStaffID <= 0 || studentID <= 0 {
		return domain.Conversation{}, domain.ErrInvalidInput
	}
	provisioner, ok := s.store.(interface {
		GetOrCreateForCurator(context.Context, int64, int64) (domain.Conversation, error)
	})
	if !ok {
		return domain.Conversation{}, domain.ErrInvalidState
	}
	conversation, err := provisioner.GetOrCreateForCurator(ctx, curatorStaffID, studentID)
	if err != nil {
		return domain.Conversation{}, err
	}
	s.PublishConversationChanged()
	return conversation, nil
}

func (s *ConversationService) ListForCurator(ctx context.Context, curatorStaffID int64) ([]domain.ConversationSummary, error) {
	if curatorStaffID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListForCurator(ctx, curatorStaffID)
}


type idempotentCuratorMessageStore interface {
	SendCuratorMessageIdempotent(context.Context, int64, int64, string, string) (domain.ConversationMessage, error)
}

func (s *ConversationService) CreateCuratorReviewFeedback(ctx context.Context, studentID, curatorStaffID int64, feedback, idempotencyKey string) error {
	feedback = strings.TrimSpace(feedback)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if s == nil || s.store == nil || studentID <= 0 || curatorStaffID <= 0 ||
		feedback == "" || len(feedback) > maxConversationMessageRunes*4 ||
		idempotencyKey == "" || len(idempotencyKey) > 128 {
		return domain.ErrInvalidInput
	}
	conversation, err := s.EnsureForCurator(ctx, curatorStaffID, studentID)
	if err != nil {
		return err
	}
	store, ok := s.store.(idempotentCuratorMessageStore)
	if !ok {
		return domain.ErrInvalidState
	}
	if _, err := store.SendCuratorMessageIdempotent(ctx, curatorStaffID, conversation.ID, feedback, idempotencyKey); err != nil {
		return err
	}
	s.PublishConversationChanged()
	return nil
}
