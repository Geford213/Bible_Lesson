package main

import (
	"context"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	analyticsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/api"
	contentcatalogdocx "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/docx"
	contentcatalogpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/postgres"
	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	contentcatalogapplication "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
	conversationsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/api"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	mentorshipapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/api"
	notificationsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type applicationServices struct {
	studentRegistrar *identityStudentStoreAdapter
	studentPrivacy   *repository.StudentRepository
	catalog          *contentCatalogHTTPAdapter
	authoring        *contentCatalogHTTPAdapter

	learning           *productionLearningAdapter
	legacyLearning     *service.LearningService
	learningSnapshots  contentcatalogapi.CourseRunSnapshotReader
	learningContentAPI contentcatalogapi.LearningContent

	conversationsAPI conversationsapi.Conversations
	mentorshipAPI    mentorshipapi.Mentorship
	notificationsAPI notificationsapi.Notifications

	conversations   *legacyConversationAdapter
	curatorLearning *legacyCuratorLearningAdapter
	staffTelegram   *legacyNotificationsAdapter
	staffReferral   *service.StaffReferralService
	staffManagement *legacyStaffManagementAdapter

	identityAccess *identityapi.Services
	analytics      analyticsapi.Analytics
}

func newApplicationServices(
	cfg config.Config,
	pools *database.Pools,
	staffReferralHMACKey []byte,
	identityAccess *identityapi.Services,
) (*applicationServices, error) {
	if pools == nil || pools.Runtime == nil || pools.System == nil {
		return nil, fmt.Errorf("application services require runtime and system PostgreSQL pools")
	}
	if identityAccess == nil || identityAccess.StudentIdentity == nil {
		return nil, fmt.Errorf("application services require Identity & Access student identity API")
	}
	runtimePool := pools.Runtime
	systemPool := pools.System

	// Student profile writes are routed through Identity & Access. The legacy
	// StudentRepository is retained only as the temporary cross-module privacy
	// export/erasure coordinator until that workflow is moved in the final cleanup.
	studentPrivacy := repository.NewStudentRepositoryWithPools(runtimePool, systemPool)
	studentStore := newIdentityStudentStoreAdapter(identityAccess.StudentIdentity)
	// Learning still consumes the legacy application DTO contract for fallback
	// reads and completion workflows; registration persistence itself is Identity-owned.
	legacyStudentService := service.NewStudentService(studentStore)

	// Content & Catalog is the source of published course/lesson/question content.
	contentCatalogStore := contentcatalogpostgres.NewStore(systemPool, newBibleChapterReferenceResolver())
	catalogUseCases := contentcatalogapplication.NewCatalogService(contentCatalogStore)
	documentAdapter := contentcatalogdocx.NewAdapter()
	authoringUseCases := contentcatalogapplication.NewAuthoringService(contentcatalogapplication.AuthoringDependencies{
		Catalog: contentCatalogStore, Categories: contentCatalogStore,
		Courses: contentCatalogStore, Lessons: contentCatalogStore,
		Questions: contentCatalogStore, Publication: contentCatalogStore,
		DocumentParser: documentAdapter, DocumentTextExtractor: documentAdapter,
	})
	catalogAPI := contentcatalogapi.NewCatalog(catalogUseCases)
	authoringAPI := contentcatalogapi.NewAuthoring(authoringUseCases)
	contentCatalogHTTP := newContentCatalogHTTPAdapter(catalogAPI, authoringAPI)

	learningContentAPI := contentcatalogapi.NewLearningContent(
		contentcatalogapplication.NewLearningContentService(contentCatalogStore),
	)
	learningSnapshots, ok := learningContentAPI.(contentcatalogapi.CourseRunSnapshotReader)
	if !ok {
		return nil, fmt.Errorf("Content & Catalog does not expose the atomic Learning snapshot contract")
	}
	learningContentAdapter := newLearningContentAdapter(catalogAPI, learningContentAPI)
	courseEnrollmentRepository := repository.NewCourseEnrollmentRepositoryWithPools(runtimePool, systemPool)
	learningService := service.NewLearningServiceWithContentReader(
		legacyStudentService,
		learningContentAdapter,
		learningContentAdapter,
		repository.NewEnrollmentRepositoryWithPools(runtimePool, systemPool),
		repository.NewAnswerRepositoryWithPools(runtimePool, systemPool),
		courseEnrollmentRepository,
		learningContentAdapter,
	)

	// Conversations owns conversation workflows and both Telegram delivery outboxes.
	conversationsModule, conversationRepository, err := newConversationsModule(pools, cfg)
	if err != nil {
		return nil, fmt.Errorf("настроить Conversations: %w", err)
	}
	conversationsAdapter := newLegacyConversationAdapter(conversationsModule)
	if conversationsAdapter == nil {
		return nil, fmt.Errorf("Conversations compatibility adapter is incomplete")
	}

	staffManagementRepository, err := repository.NewStaffManagementRepositoryWithPoolsAndReferralHMACKey(runtimePool, systemPool, staffReferralHMACKey)
	if err != nil {
		return nil, fmt.Errorf("настроить HMAC реферальных ссылок: %w", err)
	}

	referralBackfillCtx, cancelReferralBackfill := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	err = staffManagementRepository.BackfillLegacyReferralCodes(referralBackfillCtx)
	cancelReferralBackfill()
	if err != nil {
		return nil, fmt.Errorf("перенести старые реферальные коды в HMAC: %w", err)
	}

	curatorLearningRepository := repository.NewCuratorLearningRepository(systemPool)
	mentorshipModule, err := newMentorshipModule(
		staffManagementRepository,
		curatorLearningRepository,
		conversationRepository,
		conversationsModule,
	)
	if err != nil {
		return nil, fmt.Errorf("настроить Mentorship: %w", err)
	}

	notificationsModule, err := newNotificationsModule(pools)
	if err != nil {
		return nil, fmt.Errorf("настроить Notifications: %w", err)
	}

	analyticsModule, err := newAnalyticsModule(pools)
	if err != nil {
		return nil, fmt.Errorf("configure Analytics: %w", err)
	}

	// Legacy transport DTOs remain at the inbound boundary. Business workflows
	// are delegated to the new public APIs; these adapters perform only mapping.
	staffManagementLegacy := service.NewStaffManagementService(staffManagementRepository)
	staffManagementAdapter := newLegacyStaffManagementAdapter(staffManagementLegacy, mentorshipModule)
	curatorLearningAdapter := newLegacyCuratorLearningAdapter(mentorshipModule)
	staffTelegramAdapter := newLegacyNotificationsAdapter(notificationsModule)
	staffReferralService := service.NewStaffReferralService(newLegacyStaffReferralStoreAdapter(staffManagementRepository, mentorshipModule))

	return &applicationServices{
		studentRegistrar:   studentStore,
		studentPrivacy:     studentPrivacy,
		catalog:            contentCatalogHTTP,
		authoring:          contentCatalogHTTP,
		legacyLearning:     learningService,
		learningSnapshots:  learningSnapshots,
		learningContentAPI: learningContentAPI,
		conversationsAPI:   conversationsModule,
		mentorshipAPI:      mentorshipModule,
		notificationsAPI:   notificationsModule,
		conversations:      conversationsAdapter,
		curatorLearning:    curatorLearningAdapter,
		staffTelegram:      staffTelegramAdapter,
		staffReferral:      staffReferralService,
		staffManagement:    staffManagementAdapter,
		identityAccess:     identityAccess,
		analytics:          analyticsModule,
	}, nil
}
