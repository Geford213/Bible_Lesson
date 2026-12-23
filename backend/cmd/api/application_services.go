package main

import (
	"context"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	contentcatalogdocx "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/docx"
	contentcatalogpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/postgres"
	contentcatalogapplication "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type applicationServices struct {
	student              *service.StudentService
	catalog              *contentCatalogHTTPAdapter
	authoring            *contentCatalogHTTPAdapter
	learning             *service.LearningService
	curatorLearning      *service.CuratorLearningService
	conversations        *service.ConversationService
	staffTelegram        *service.StaffTelegramService
	staffReferral        *service.StaffReferralService
	staffManagementStore service.StaffManagementStore
	staffAuth            *service.StaffAuthService
	staffManagement      *service.StaffManagementService
	identityAccess       *identityapi.Services
}

func newApplicationServices(cfg config.Config, pools *database.Pools, staffReferralHMACKey []byte) (*applicationServices, error) {
	runtimePool := pools.Runtime
	systemPool := pools.System

	studentRepository := repository.NewStudentRepositoryWithPools(runtimePool, systemPool)
	studentService := service.NewStudentService(studentRepository)
	// Content & Catalog now owns the learner catalogue, staff authoring and DOCX
	// use cases. The HTTP adapter below preserves the existing legacy transport DTOs.
	catalogRepository := repository.NewCatalogRepository(systemPool)
	contentRepository := repository.NewContentRepository(systemPool)
	contentCatalogStore := contentcatalogpostgres.NewStore(systemPool, newBibleChapterReferenceResolver())
	catalogUseCases := contentcatalogapplication.NewCatalogService(contentCatalogStore)
	documentAdapter := contentcatalogdocx.NewAdapter()
	authoringUseCases := contentcatalogapplication.NewAuthoringService(contentcatalogapplication.AuthoringDependencies{
		Catalog: contentCatalogStore, Categories: contentCatalogStore,
		Courses: contentCatalogStore, Lessons: contentCatalogStore,
		Questions: contentCatalogStore, Publication: contentCatalogStore,
		DocumentParser: documentAdapter, DocumentTextExtractor: documentAdapter,
	})
	contentCatalogAPI := newContentCatalogHTTPAdapter(catalogUseCases, authoringUseCases)
	courseEnrollmentRepository := repository.NewCourseEnrollmentRepositoryWithPools(runtimePool, systemPool)
	curatorLearningService := service.NewCuratorLearningService(repository.NewCuratorLearningRepository(systemPool))
	// Learning keeps ownership of course-run snapshots and progress, but obtains
	// immutable question content through the Content & Catalog module contract.
	learningContentReader := newLearningContentAdapter(contentCatalogStore)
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
		catalog:              contentCatalogAPI,
		authoring:            contentCatalogAPI,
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
