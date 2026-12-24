package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	conversationslegacy "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/adapters/legacy"
	conversationsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/api"
	conversationsapp "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/application"
	learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	learningports "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	mentorshiplegacy "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/adapters/legacy"
	mentorshipapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/api"
	mentorshipapp "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/application"
	mentorshipdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
	notificationslegacy "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/adapters/legacy"
	notificationsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/api"
	notificationsapp "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
)

func newConversationsModule(
	pools *database.Pools,
	cfg config.Config,
) (conversationsapi.Conversations, *repository.ConversationRepository, error) {
	if pools == nil || pools.Runtime == nil || pools.System == nil {
		return nil, nil, fmt.Errorf("Conversations requires runtime and system PostgreSQL pools")
	}
	conversationRepository := repository.NewConversationRepositoryWithPools(pools.Runtime, pools.System)
	deliveryRepository := repository.NewConversationDeliveryRepository(pools.System)
	store := conversationslegacy.NewStore(conversationRepository, deliveryRepository)
	service := conversationsapp.NewService(store, store, conversationsapp.ResponseWaitPolicy{
		FirstReminderAfter:  cfg.CuratorReminderFirstAfter,
		SecondReminderAfter: cfg.CuratorReminderSecondAfter,
		EscalationAfter:     cfg.CuratorEscalationAfter,
	})
	module := conversationsapi.NewConversations(service)
	if module == nil {
		return nil, nil, fmt.Errorf("Conversations public API could not be constructed")
	}
	return module, conversationRepository, nil
}

func newMentorshipModule(
	assignments *repository.StaffManagementRepository,
	reviews *repository.CuratorLearningRepository,
	conversations *repository.ConversationRepository,
	events conversationsapi.Conversations,
) (mentorshipapi.Mentorship, error) {
	if assignments == nil || reviews == nil || conversations == nil || events == nil {
		return nil, fmt.Errorf("Mentorship requires assignment/review stores and Conversations")
	}
	store := mentorshiplegacy.NewStore(assignments, reviews, conversations)
	service := mentorshipapp.NewService(store, store, events)
	module := mentorshipapi.NewMentorship(service)
	if module == nil {
		return nil, fmt.Errorf("Mentorship public API could not be constructed")
	}
	return module, nil
}

func newNotificationsModule(pools *database.Pools) (notificationsapi.Notifications, error) {
	if pools == nil || pools.System == nil {
		return nil, fmt.Errorf("Notifications requires the trusted system PostgreSQL pool")
	}
	store := notificationslegacy.NewStore(
		repository.NewStaffTelegramRepository(pools.System),
		repository.NewStaffEventNotificationRepository(pools.System),
	)
	service := notificationsapp.NewService(store, store)
	module := notificationsapi.NewNotifications(service)
	if module == nil {
		return nil, fmt.Errorf("Notifications public API could not be constructed")
	}
	return module, nil
}

type mentorshipCourseCoordinatorAdapter struct {
	module mentorshipapi.Mentorship
}

func (adapter mentorshipCourseCoordinatorAdapter) EnsureCourseCoordinator(
	ctx context.Context,
	studentID learningdomain.StudentID,
) (learningports.CourseCoordinator, error) {
	if adapter.module == nil || !studentID.IsValid() {
		return learningports.CourseCoordinator{}, learningdomain.ErrInvalidState
	}
	coordinator, err := adapter.module.EnsureCourseCoordinator(ctx, int64(studentID))
	if err != nil {
		switch {
		case errors.Is(err, mentorshipdomain.ErrNoCurator):
			return learningports.CourseCoordinator{}, learningdomain.ErrNoCurator
		case errors.Is(err, mentorshipdomain.ErrNotFound):
			return learningports.CourseCoordinator{}, learningdomain.ErrNotFound
		case errors.Is(err, mentorshipdomain.ErrInvalidInput):
			return learningports.CourseCoordinator{}, learningdomain.ErrInvalidInput
		case errors.Is(err, mentorshipdomain.ErrInvalidState):
			return learningports.CourseCoordinator{}, learningdomain.ErrInvalidState
		default:
			return learningports.CourseCoordinator{}, err
		}
	}
	if coordinator.StaffID <= 0 {
		return learningports.CourseCoordinator{}, learningdomain.ErrInvalidState
	}
	return learningports.CourseCoordinator{StaffID: coordinator.StaffID}, nil
}

var _ learningports.CourseCoordinatorAssigner = mentorshipCourseCoordinatorAdapter{}
