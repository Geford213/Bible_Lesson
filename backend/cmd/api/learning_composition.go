package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	legacyDomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	learningcontentcatalog "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/contentcatalog"
	learningidentityaccess "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/identityaccess"
	learningpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/postgres"
	learningreferrals "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/referrals"
	learningapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/api"
	learningapplication "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	learningports "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	referralspostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/adapters/postgres"
	referralsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/api"
	referralsapplication "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/telegrambot"
)

// legacyCourseCoordinatorBoundary fails closed until Mentorship's
// transaction-aware coordinator contract is introduced. Its caller rolls back
// the Learning Unit of Work before choosing the existing atomic compatibility path.
type legacyCourseCoordinatorBoundary struct{}

func (legacyCourseCoordinatorBoundary) EnsureCourseCoordinator(
	_ context.Context,
	_ learningdomain.StudentID,
) (learningports.CourseCoordinator, error) {
	return learningports.CourseCoordinator{}, learningdomain.ErrNoCurator
}

func newLearningModule(
	pools *database.Pools,
	identityAccess identityapi.StudentAccessService,
	snapshots contentcatalogapi.CourseRunSnapshotReader,
) (learningapi.Learning, error) {
	if pools == nil || pools.Runtime == nil || identityAccess == nil || snapshots == nil {
		return nil, fmt.Errorf("Learning requires runtime PostgreSQL, Identity student access and Content & Catalog snapshot adapters")
	}

	studentAccess := learningidentityaccess.NewStudentAccessAdapter(identityAccess)
	snapshotReader := learningcontentcatalog.NewSnapshotReader(snapshots)
	policyReader := learningreferrals.NewCourseModePolicyReader(
		referralsapi.NewStudentCourseModePolicyReader(
			referralsapplication.NewCourseModePolicyService(
				referralspostgres.NewStudentCourseModePolicyRepository(),
			),
		),
	)
	if studentAccess == nil || snapshotReader == nil || policyReader == nil {
		return nil, fmt.Errorf("Learning outbound adapters are incomplete")
	}

	runStore := learningpostgres.NewCourseRunStore(pools.Runtime)
	unitOfWork := learningpostgres.NewStudentUnitOfWork(pools.Runtime)
	startCourseRun := learningapplication.NewStartCourseRunService(
		unitOfWork,
		studentAccess,
		studentAccess,
		runStore,
		policyReader,
		snapshotReader,
		legacyCourseCoordinatorBoundary{},
	)
	openCourseRunLesson := learningapplication.NewOpenCourseRunLessonService(studentAccess, runStore)
	module := learningapi.NewLearning(startCourseRun, openCourseRunLesson)
	if module == nil {
		return nil, fmt.Errorf("Learning public API could not be constructed")
	}
	return module, nil
}

// productionLearningAdapter is the Learning dependency injected into both
// HTTP Mini App and Telegram. New course-run creation and frozen-snapshot access
// go through Learning's Public API; lesson answer/progress persistence remains
// compatible with the legacy service until the following migration stage.
type productionLearningAdapter struct {
	*service.LearningService
	module learningapi.Learning
}

func newProductionLearningAdapter(
	legacy *service.LearningService,
	module learningapi.Learning,
) *productionLearningAdapter {
	if legacy == nil || module == nil {
		return nil
	}
	return &productionLearningAdapter{LearningService: legacy, module: module}
}

func (adapter *productionLearningAdapter) StartCourse(
	ctx context.Context,
	studentID, courseID int64,
	mode string,
) (legacyDomain.CourseEnrollmentProgress, error) {
	if adapter == nil || adapter.LearningService == nil || adapter.module == nil {
		return legacyDomain.CourseEnrollmentProgress{}, legacyDomain.ErrInvalidState
	}
	run, err := adapter.module.StartCourseRun(ctx, learningapi.StartCourseRunCommand{
		StudentID: studentID,
		CourseID:  courseID,
		Mode:      mode,
	})
	if errors.Is(err, learningapi.ErrNoCurator) || errors.Is(err, learningapi.ErrActiveCourse) {
		// The module Unit of Work has already rolled back. The legacy workflow
		// temporarily retains its coordinator integration and active-run DTO.
		return adapter.LearningService.StartCourse(ctx, studentID, courseID, mode)
	}
	if err != nil {
		return legacyDomain.CourseEnrollmentProgress{}, mapLearningAPIError(err)
	}
	if run.ID <= 0 || run.StudentID != studentID || run.CourseID != courseID {
		return legacyDomain.CourseEnrollmentProgress{}, legacyDomain.ErrInvalidState
	}

	progress, err := adapter.LearningService.ActiveCourse(ctx, studentID)
	if err != nil {
		return legacyDomain.CourseEnrollmentProgress{}, err
	}
	if progress.Enrollment.ID != run.ID ||
		progress.Enrollment.CourseID != run.CourseID ||
		progress.Enrollment.Mode != run.Mode {
		return legacyDomain.CourseEnrollmentProgress{}, legacyDomain.ErrInvalidState
	}
	return progress, nil
}

func (adapter *productionLearningAdapter) StartLessonForCourse(
	ctx context.Context,
	studentID, courseRunID, courseID, lessonID int64,
) (legacyDomain.Progress, error) {
	if adapter == nil || adapter.LearningService == nil || adapter.module == nil {
		return legacyDomain.Progress{}, legacyDomain.ErrInvalidState
	}
	opened, err := adapter.module.GetOpenableCourseRunLesson(ctx, learningapi.OpenCourseRunLessonCommand{
		StudentID:   studentID,
		CourseRunID: courseRunID,
		LessonID:    lessonID,
	})
	if err != nil {
		return legacyDomain.Progress{}, mapLearningAPIError(err)
	}
	if opened.LessonID != lessonID {
		return legacyDomain.Progress{}, legacyDomain.ErrInvalidState
	}
	return adapter.LearningService.StartLessonForCourse(ctx, studentID, courseRunID, courseID, lessonID)
}

func mapLearningAPIError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, learningapi.ErrInvalidInput):
		return legacyDomain.ErrInvalidInput
	case errors.Is(err, learningapi.ErrInvalidState):
		return legacyDomain.ErrInvalidState
	case errors.Is(err, learningapi.ErrNotFound):
		return legacyDomain.ErrNotFound
	case errors.Is(err, learningapi.ErrActiveCourse):
		return legacyDomain.ErrActiveCourse
	case errors.Is(err, learningapi.ErrNoCurator):
		return legacyDomain.ErrNoCurator
	case errors.Is(err, learningapi.ErrLegacyProgress):
		return legacyDomain.ErrLegacyProgress
	case errors.Is(err, learningapi.ErrStudentInactive):
		return legacyDomain.ErrInvalidState
	default:
		return err
	}
}

var (
	_ telegrambot.LearningNavigator          = (*productionLearningAdapter)(nil)
	_ telegrambot.CourseEnrollmentNavigator = (*productionLearningAdapter)(nil)
)
