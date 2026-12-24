package main

import (
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	learningcontentcatalog "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/contentcatalog"
	learningidentityaccess "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/identityaccess"
	learningpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/postgres"
	learningapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/api"
	learningapplication "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

type learningStudentModules struct {
	student     learningapi.StudentLearning
	processing  learningapi.AnswerAttemptProcessing
}

// newLearningStudentModules wires the learner-owned persistence use cases.
// Runtime is used only by the student-scoped Unit of Work. The grading
// transition adapter receives only the separate trusted system pool.
func newLearningStudentModules(
	pools *database.Pools,
	identityAccess identityapi.StudentAccessService,
	content contentcatalogapi.LearningContent,
) (*learningStudentModules, error) {
	if pools == nil || pools.Runtime == nil || pools.System == nil ||
		identityAccess == nil || content == nil {
		return nil, fmt.Errorf("Learning student persistence requires runtime/system pools, Identity access and Content Catalog")
	}
	studentAccess := learningidentityaccess.NewStudentAccessAdapter(identityAccess)
	runStore := learningpostgres.NewCourseRunStore(pools.Runtime)
	uow := learningpostgres.NewStudentUnitOfWork(pools.Runtime)
	questionReader := learningcontentcatalog.NewQuestionReader(content)
	progressStore := learningpostgres.NewLessonProgressStore(pools.Runtime)
	openable := learningapplication.NewOpenCourseRunLessonService(studentAccess, runStore)
	if studentAccess == nil || questionReader == nil || progressStore == nil || openable == nil {
		return nil, fmt.Errorf("Learning student persistence adapters are incomplete")
	}
	studentUseCases := learningapplication.NewStudentLearningService(
		uow, studentAccess, studentAccess, runStore, openable, progressStore, questionReader,
	)
	processingStore := learningpostgres.NewAnswerAttemptProcessingStore(pools.System)
	processingUseCases := learningapplication.NewAnswerAttemptProcessingService(processingStore)
	studentAPI := learningapi.NewStudentLearning(studentUseCases)
	processingAPI := learningapi.NewAnswerAttemptProcessing(processingUseCases)
	if studentAPI == nil || processingAPI == nil {
		return nil, fmt.Errorf("Learning student APIs could not be constructed")
	}
	return &learningStudentModules{student: studentAPI, processing: processingAPI}, nil
}
