package api

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

type apiTransactionRunner struct{}

func (apiTransactionRunner) WithinStudent(
	ctx context.Context,
	_ domain.StudentID,
	work func(context.Context) error,
) error {
	return work(ctx)
}

type apiStudentAccess struct{}

func (apiStudentAccess) RequireActiveStudent(context.Context, domain.StudentID) error {
	return nil
}

type apiContentReader struct {
	err error
}

func (reader apiContentReader) GetPublishedCourseRunSnapshot(
	_ context.Context,
	courseID domain.CourseID,
) (ports.PublishedCourseRunSnapshot, error) {
	if reader.err != nil {
		return ports.PublishedCourseRunSnapshot{}, reader.err
	}
	return ports.PublishedCourseRunSnapshot{
		CourseID: int64(courseID),
		Lessons: []ports.PublishedCourseRunLesson{
			{LessonID: 31, LessonVersionID: 301, Position: 1, QuestionCount: 15},
			{LessonID: 32, LessonVersionID: 302, Position: 2, QuestionCount: 15},
		},
	}, nil
}

type apiCoordinator struct {
	err error
}

func (coordinator apiCoordinator) EnsureCourseCoordinator(
	context.Context,
	domain.StudentID,
) (int64, error) {
	if coordinator.err != nil {
		return 0, coordinator.err
	}
	return 81, nil
}

type apiCourseRunRepository struct {
	createErr error
	created   domain.CourseRun
}

func (repository *apiCourseRunRepository) LoadStartState(
	context.Context,
	domain.StudentID,
	domain.CourseID,
) (ports.CourseRunStartState, error) {
	return ports.CourseRunStartState{}, nil
}

func (repository *apiCourseRunRepository) NextIdentity(
	context.Context,
	domain.StudentID,
	domain.CourseID,
) (domain.CourseRunID, domain.RunNumber, error) {
	id, _ := domain.NewCourseRunID(701)
	number, _ := domain.NewRunNumber(4)
	return id, number, nil
}

func (repository *apiCourseRunRepository) Create(
	_ context.Context,
	run domain.CourseRun,
	_ int64,
) error {
	repository.created = run
	return repository.createErr
}

func (repository *apiCourseRunRepository) Resume(
	context.Context,
	domain.CourseRun,
	int64,
) error {
	return nil
}

func (repository *apiCourseRunRepository) UpdateCoordinatorProjection(
	context.Context,
	domain.CourseRunID,
	int64,
) error {
	return nil
}

func newPublicLearning(t *testing.T, content ports.PublishedCourseRunSnapshotReader, coordinator ports.CourseCoordinator) (
	Learning,
	*apiCourseRunRepository,
) {
	t.Helper()

	repository := &apiCourseRunRepository{}
	useCase, err := application.NewStartCourseRun(application.StartCourseRunDependencies{
		Transactions: apiTransactionRunner{},
		Students:     apiStudentAccess{},
		Content:      content,
		CourseRuns:   repository,
		Coordinators: coordinator,
	})
	if err != nil {
		t.Fatalf("создать application use case: %v", err)
	}
	return NewLearning(useCase), repository
}

func TestPublicLearningStartsCourseRunWithModuleDTO(t *testing.T) {
	learning, repository := newPublicLearning(
		t,
		apiContentReader{},
		apiCoordinator{},
	)

	run, err := learning.StartCourseRun(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err != nil {
		t.Fatalf("запустить курс через public API: %v", err)
	}
	if run.ID != 701 || run.StudentID != 7 || run.CourseID != 17 ||
		run.RunNumber != 4 || run.Mode != "ai" || run.Status != "in_progress" {
		t.Fatalf("public API вернул неверный course run DTO: %+v", run)
	}
	if len(run.Lessons) != 2 ||
		run.Lessons[0].LessonID != 31 || run.Lessons[0].LessonVersionID != 301 ||
		run.Lessons[1].LessonID != 32 || run.Lessons[1].LessonVersionID != 302 {
		t.Fatalf("public API не сохранил точный lesson snapshot: %+v", run.Lessons)
	}
	if repository.created.ID() != 701 {
		t.Fatalf("application use case не был вызван")
	}
}

func TestPublicLearningMapsInvalidInput(t *testing.T) {
	learning, _ := newPublicLearning(t, apiContentReader{}, apiCoordinator{})

	_, err := learning.StartCourseRun(context.Background(), StartCourseRunCommand{
		StudentID: 0,
		CourseID:  17,
		Mode:      "ai",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ожидалась публичная ErrInvalidInput, получено %v", err)
	}
}

func TestPublicLearningMapsNoCurator(t *testing.T) {
	learning, repository := newPublicLearning(t, apiContentReader{}, apiCoordinator{
		err: ports.ErrNoCourseCoordinator,
	})

	_, err := learning.StartCourseRun(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "curator",
	})
	if !errors.Is(err, ErrNoCurator) {
		t.Fatalf("ожидалась публичная ErrNoCurator, получено %v", err)
	}
	if repository.created.ID().IsValid() {
		t.Fatal("прохождение не должно сохраняться без куратора")
	}
}

func TestPublicLearningMapsInvalidPublishedSnapshot(t *testing.T) {
	learning, repository := newPublicLearning(t, apiContentReader{
		err: application.ErrInvalidPublishedCourseSnapshot,
	}, apiCoordinator{})

	_, err := learning.StartCourseRun(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if !errors.Is(err, ErrInvalidState) {
		t.Fatalf("ожидалась публичная ErrInvalidState, получено %v", err)
	}
	if repository.created.ID().IsValid() {
		t.Fatal("при ошибке snapshot прохождение не должно сохраняться")
	}
}
