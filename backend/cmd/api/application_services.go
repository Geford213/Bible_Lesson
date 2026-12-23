package main

import (
	"context"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	contentcatalogpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/postgres"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type applicationServices struct {
	student              *service.StudentService
	catalog              *service.CatalogService
	authoring            *service.AuthoringService
	learning             *service.LearningService
	curatorLearning      *service.CuratorLearningService
	conversations        *service.ConversationService
	staffTelegram        *service.StaffTelegramService
	staffReferral        *service.StaffReferralService
	staffManagementStore service.StaffManagementStore
	staffAuth            *service.StaffAuthService
	staffManagement      *service.StaffManagementService
}

func newApplicationServices(cfg config.Config, pools *database.Pools, staffReferralHMACKey []byte) (*applicationServices, error) {
	runtimePool := pools.Runtime
	systemPool := pools.System

	studentRepository := repository.NewStudentRepositoryWithPools(runtimePool, systemPool)
	studentService := service.NewStudentService(studentRepository)
	catalogRepository := repository.NewCatalogRepository(systemPool)
	contentRepository := repository.NewContentRepository(systemPool)
	catalogService := service.NewCatalogService(catalogRepository, contentRepository)
	authoringService := service.NewAuthoringService(catalogRepository)
	courseEnrollmentRepository := repository.NewCourseEnrollmentRepositoryWithPools(runtimePool, systemPool)
	curatorLearningService := service.NewCuratorLearningService(repository.NewCuratorLearningRepository(systemPool))
	// Learning keeps ownership of course-run snapshots and progress, but obtains
	// immutable question content through the Content & Catalog module contract.
	learningContentReader := newLearningContentAdapter(contentcatalogpostgres.NewStore(systemPool, nil))
	learningService := service.NewLearningServiceWithContentReader(
		studentService,
		catalogRepository,
		contentRepository,
		repository.NewEnrollmentRepositoryWithPools(runtimePool, systemPool),
		repository.NewAnswerRepositoryWithPools(runtimePool, systemPool),
		courseEnrollmentRepository,
		learningContentReader,
	)
	conversationService := service.NewConversationServiceWithPolicy(
		repository.NewConversationRepositoryWithPools(runtimePool, systemPool),
		service.ResponseWaitPolicy{
			FirstReminderAfter:  cfg.CuratorReminderFirstAfter,
			SecondReminderAfter: cfg.CuratorReminderSecondAfter,
			EscalationAfter:     cfg.CuratorEscalationAfter,
		},
	)
	staffTelegramService := service.NewStaffTelegramService(repository.NewStaffTelegramRepository(systemPool))
	staffManagementRepository, err := repository.NewStaffManagementRepositoryWithReferralHMACKey(systemPool, staffReferralHMACKey)
	if err != nil {
		return nil, fmt.Errorf("настроить HMAC реферальных ссылок: %w", err)
	}

	referralBackfillCtx, cancelReferralBackfill := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	err = staffManagementRepository.BackfillLegacyReferralCodes(referralBackfillCtx)
	cancelReferralBackfill()
	if err != nil {
		return nil, fmt.Errorf("перенести старые реферальные коды в HMAC: %w", err)
	}

	return &applicationServices{
		student:              studentService,
		catalog:              catalogService,
		authoring:            authoringService,
		learning:             learningService,
		curatorLearning:      curatorLearningService,
		conversations:        conversationService,
		staffTelegram:        staffTelegramService,
		staffReferral:        service.NewStaffReferralService(staffManagementRepository, conversationService),
		staffManagementStore: staffManagementRepository,
	}, nil
}

func (s *applicationServices) configureStaffServices(authStore service.StaffAuthStore, mfaEncryptionKey []byte) error {
	staffAuthService, err := service.NewStaffAuthServiceWithMFA(authStore, mfaEncryptionKey)
	if err != nil {
		return fmt.Errorf("настроить обязательную MFA сотрудников: %w", err)
	}
	s.staffAuth = staffAuthService
	s.staffManagement = service.NewStaffManagementServiceWithMFAReauth(
		s.staffManagementStore, staffAuthService, s.conversations,
	)
	return nil
}
