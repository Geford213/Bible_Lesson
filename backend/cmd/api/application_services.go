package main

import (
	"context"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	contentcatalogdocx "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/docx"
	contentcatalogpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/postgres"
	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	contentcatalogapplication "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type applicationServices struct {
	student            *service.StudentService
	catalog            *contentCatalogHTTPAdapter
	authoring          *contentCatalogHTTPAdapter
	learning           *productionLearningAdapter
	legacyLearning     *service.LearningService
	learningSnapshots  contentcatalogapi.CourseRunSnapshotReader
	learningContentAPI contentcatalogapi.LearningContent
	curatorLearning    *service.CuratorLearningService
	conversations      *service.ConversationService
	staffTelegram      *service.StaffTelegramService
	staffReferral      *service.StaffReferralService
	staffManagement    *service.StaffManagementService
	identityAccess     *identityapi.Services
}

func newApplicationServices(cfg config.Config, pools *database.Pools, staffReferralHMACKey []byte) (*applicationServices, error) {
	runtimePool := pools.Runtime
	systemPool := pools.System

	studentRepository := repository.NewStudentRepositoryWithPools(runtimePool, systemPool)
	studentService := service.NewStudentService(studentRepository)
	// Content & Catalog owns published content and staff authoring. Its public
	// APIs back both HTTP and Learning; Learning keeps snapshots and progress.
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

	courseEnrollmentRepository := repository.NewCourseEnrollmentRepositoryWithPools(runtimePool, systemPool)
	curatorLearningService := service.NewCuratorLearningService(repository.NewCuratorLearningRepository(systemPool))
	learningContentAPI := contentcatalogapi.NewLearningContent(
		contentcatalogapplication.NewLearningContentService(contentCatalogStore),
	)
	learningSnapshots, ok := learningContentAPI.(contentcatalogapi.CourseRunSnapshotReader)
	if !ok {
		return nil, fmt.Errorf("Content & Catalog does not expose the atomic Learning snapshot contract")
	}
	learningContentAdapter := newLearningContentAdapter(catalogAPI, learningContentAPI)
	learningService := service.NewLearningServiceWithContentReader(
		studentService,
		learningContentAdapter,
		learningContentAdapter,
		repository.NewEnrollmentRepositoryWithPools(runtimePool, systemPool),
		repository.NewAnswerRepositoryWithPools(runtimePool, systemPool),
		courseEnrollmentRepository,
		learningContentAdapter,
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
		student:            studentService,
		catalog:            contentCatalogHTTP,
		authoring:          contentCatalogHTTP,
		legacyLearning:     learningService,
		learningSnapshots:  learningSnapshots,
		learningContentAPI: learningContentAPI,
		curatorLearning:    curatorLearningService,
		conversations:      conversationService,
		staffTelegram:      staffTelegramService,
		staffReferral:      service.NewStaffReferralService(staffManagementRepository, conversationService),
		staffManagement:    service.NewStaffManagementService(staffManagementRepository, conversationService),
	}, nil
}
