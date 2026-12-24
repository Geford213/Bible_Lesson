package api

import (
	"context"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/domain"
	"time"
)

// Conversations is the stable cross-module and inbound transport contract.
type Conversations interface {
	GetForStudent(context.Context, int64) (domain.Conversation, error)
	GetOrCreateForStudent(context.Context, int64) (domain.Conversation, error)
	EnsureForCurator(context.Context, int64, int64) (domain.Conversation, error)
	ListForCurator(context.Context, int64) ([]domain.Summary, error)
	ListMessagesForCurator(context.Context, int64, int64, int64, int) ([]domain.Message, error)
	ListMessagesForStudent(context.Context, int64, int64, int64, int) ([]domain.Message, error)
	CreateStudentMessage(context.Context, domain.CreateStudentMessageParams) (domain.Message, error)
	CreateStudentMiniAppMessage(context.Context, domain.CreateMiniAppMessageParams) (domain.Message, error)
	SendCuratorMessage(context.Context, int64, int64, string) (domain.Message, error)
	MarkReadForCurator(context.Context, int64, int64) (int64, error)
	MarkReadForStudent(context.Context, int64, int64) (int64, error)
	UnreadCountForCurator(context.Context, int64) (int64, error)
	UnreadCountForStudent(context.Context, int64) (int64, error)
	SetStudentChatMode(context.Context, int64, bool) error
	SetStudentLessonMode(context.Context, int64, bool) error
	LeaveStudentInteraction(context.Context, int64) error
	IsStudentChatMode(context.Context, int64) (bool, error)
	ClaimDueDelivery(context.Context, time.Duration) (domain.Delivery, error)
	MarkDeliverySent(context.Context, int64) error
	ScheduleDeliveryRetry(context.Context, int64, string, time.Duration) error
	MarkDeliveryFailed(context.Context, int64, string) error
	CheckCuratorDelivery(context.Context, int64, int64, int64) (domain.DeliveryAuthorization, error)
	IsCurrentAdminEscalation(context.Context, int64, int64, int64) (bool, error)
	DeferDelivery(context.Context, int64, time.Time) error
	MarkDeliveryCancelled(context.Context, int64) error
	PublishConversationChanged()
	SubscribeEvents() (<-chan struct{}, func())
}

func NewConversations(service *application.Service) Conversations {
	if service == nil {
		return nil
	}
	return service
}

var _ Conversations = (*application.Service)(nil)
