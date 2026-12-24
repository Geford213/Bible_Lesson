package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

type fakeStudentTransactionRunner struct {
	calls int
	err   error
}

func (runner *fakeStudentTransactionRunner) WithinStudent(
	ctx context.Context,
	studentID domain.StudentID,
	work func(context.Context) error,
) error {
	runner.calls++
	if runner.err != nil {
		return runner.err
	}
	return work(ctx)
}

type fakeStudentAccess struct {
	calls int
	err   error
}

func (access *fakeStudentAccess) RequireActiveStudent(
	_ context.Context,
	_ domain.StudentID,
) error {
	access.calls++
	return access.err
}

type fakePublishedCourseReader struct {
	snapshot ports.PublishedCourseRunSnapshot
	err      error
	calls    int
}

func (reader *fakePublishedCourseReader) GetPublishedCourseRunSnapshot(
	_ context.Context,
	_ domain.CourseID,
) (ports.PublishedCourseRunSnapshot, error) {
	reader.calls++
	return reader.snapshot, reader.err
}

type fakeCourseCoordinator struct {
	staffID int64
	err     error
	calls   int
}

func (coordinator *fakeCourseCoordinator) EnsureCourseCoordinator(
	_ context.Context,
	_ domain.StudentID,
) (int64, error) {
	coordinator.calls++
	return coordinator.staffID, coordinator.err
}

type fakeCourseRunRepository struct {
	state                    ports.CourseRunStartState

	nextID                   domain.CourseRunID
	nextNumber               domain.RunNumber

	loadCalls                int
	nextCalls                int
	createCalls              int
	resumeCalls              int
	assignCoordinatorCalls   int
	assignedCoordinatorStaff int64
	assignedRunID            domain.CourseRunID
	assignCoordinatorErr     error
	createdRun               domain.CourseRun
	resumedRun               domain.CourseRun
	createdStaff             int64
	resumedStaff             int64
	loadErr                  error
	nextIdentityErr          error
	createErr                error
	resumeErr                error
}

func (repository *fakeCourseRunRepository) LoadStartState(
	_ context.Context,
	_ domain.StudentID,
	_ domain.CourseID,
) (ports.CourseRunStartState, error) {
	repository.loadCalls++
	return repository.state, repository.loadErr
}

func (repository *fakeCourseRunRepository) NextIdentity(
	_ context.Context,
	_ domain.StudentID,
	_ domain.CourseID,
) (domain.CourseRunID, domain.RunNumber, error) {
	repository.nextCalls++
	return repository.nextID, repository.nextNumber, repository.nextIdentityErr
}

func (repository *fakeCourseRunRepository) Create(
	_ context.Context,
	run domain.CourseRun,
	curatorStaffID int64,
) error {
	repository.createCalls++
	repository.createdRun = run
	repository.createdStaff = curatorStaffID
	return repository.createErr
}

func (repository *fakeCourseRunRepository) Resume(
	_ context.Context,
	run domain.CourseRun,
	curatorStaffID int64,
) error {
	repository.resumeCalls++
	repository.resumedRun = run
	repository.resumedStaff = curatorStaffID
	return repository.resumeErr
}

func (repository *fakeCourseRunRepository) AssignCoordinator(
	_ context.Context,
	runID domain.CourseRunID,
	curatorStaffID int64,
) error {
	repository.assignCoordinatorCalls++
	repository.assignedRunID = runID
	repository.assignedCoordinatorStaff = curatorStaffID
	return repository.assignCoordinatorErr
}

func newStartCourseRunFixture(t *testing.T) (
	*StartCourseRun,
	*fakeStudentTransactionRunner,
	*fakeStudentAccess,
	*fakePublishedCourseReader,
	*fakeCourseRunRepository,
	*fakeCourseCoordinator,
) {
	t.Helper()

	transactions := &fakeStudentTransactionRunner{}
	students := &fakeStudentAccess{}
	content := &fakePublishedCourseReader{
		snapshot: ports.PublishedCourseRunSnapshot{
			CourseID: 17,
			Lessons: []ports.PublishedCourseRunLesson{
				{LessonID: 22, LessonVersionID: 302, Position: 2, QuestionCount: 15},
				{LessonID: 21, LessonVersionID: 301, Position: 1, QuestionCount: 15},
			},
		},
	}
	courseRuns := &fakeCourseRunRepository{
		nextID:     501,
		nextNumber: 3,
	}
	coordinators := &fakeCourseCoordinator{staffID: 81}

	useCase, err := NewStartCourseRun(StartCourseRunDependencies{
		Transactions: transactions,
		Students:     students,
		Content:      content,
		CourseRuns:   courseRuns,
		Coordinators: coordinators,
	})
	if err != nil {
		t.Fatalf("создать StartCourseRun: %v", err)
	}

	return useCase, transactions, students, content, courseRuns, coordinators
}

func courseRunState(
	t *testing.T,
	courseID int64,
	status domain.CourseRunStatus,
	mode domain.CourseRunMode,
) domain.CourseRunState {
	t.Helper()

	studentID, err := domain.NewStudentID(7)
	if err != nil {
		t.Fatal(err)
	}
	runID, err := domain.NewCourseRunID(701)
	if err != nil {
		t.Fatal(err)
	}
	course, err := domain.NewCourseID(courseID)
	if err != nil {
		t.Fatal(err)
	}
	firstLessonID, err := domain.NewLessonID(41)
	if err != nil {
		t.Fatal(err)
	}
	firstVersionID, err := domain.NewLessonVersionID(401)
	if err != nil {
		t.Fatal(err)
	}
	position, err := domain.NewLessonPosition(1)
	if err != nil {
		t.Fatal(err)
	}
	lesson, err := domain.NewCourseRunLesson(firstLessonID, firstVersionID, position)
	if err != nil {
		t.Fatal(err)
	}
	runNumber, err := domain.NewRunNumber(2)
	if err != nil {
		t.Fatal(err)
	}

	return domain.CourseRunState{
		ID:        runID,
		StudentID: studentID,
		CourseID:  course,
		RunNumber: runNumber,
		Mode:      mode,
		Status:    status,
		Lessons:   []domain.CourseRunLesson{lesson},
	}
}

func TestStartCourseRunCreatesRunFromExactPublishedSnapshot(t *testing.T) {
	useCase, transactions, students, content, courseRuns, coordinators := newStartCourseRunFixture(t)

	run, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err != nil {
		t.Fatalf("создать прохождение курса: %v", err)
	}

	if transactions.calls != 1 || students.calls != 1 {
		t.Fatalf("ожидалась одна student transaction и одна identity-проверка: transactions=%d students=%d",
			transactions.calls, students.calls)
	}
	if content.calls != 1 || courseRuns.loadCalls != 1 || courseRuns.nextCalls != 1 {
		t.Fatalf("неожиданный порядок загрузки данных: content=%d state=%d identity=%d",
			content.calls, courseRuns.loadCalls, courseRuns.nextCalls)
	}
	if courseRuns.createCalls != 1 || courseRuns.resumeCalls != 0 {
		t.Fatalf("неожиданные операции repository: create=%d resume=%d",
			courseRuns.createCalls, courseRuns.resumeCalls)
	}
	if coordinators.calls != 0 {
		t.Fatalf("AI-прохождение не должно назначать куратора: calls=%d", coordinators.calls)
	}
	if run.ID() != 501 || run.RunNumber() != 3 || run.Mode() != domain.CourseRunModeAI {
		t.Fatalf("неверная идентичность или режим запуска: id=%d number=%d mode=%s",
			run.ID(), run.RunNumber(), run.Mode())
	}

	lessons := run.Snapshot().Lessons()
	if len(lessons) != 2 {
		t.Fatalf("ожидалось 2 урока в snapshot, получено %d", len(lessons))
	}
	if lessons[0].LessonID() != 21 || lessons[0].LessonVersionID() != 301 ||
		lessons[1].LessonID() != 22 || lessons[1].LessonVersionID() != 302 {
		t.Fatalf("snapshot не сохранил точные версии и порядок Content Catalog: %+v", lessons)
	}
}

func TestStartCourseRunKeepsModeOfExistingActiveRun(t *testing.T) {
	useCase, _, _, content, courseRuns, coordinators := newStartCourseRunFixture(t)
	active := courseRunState(t, 17, domain.CourseRunStatusInProgress, domain.CourseRunModeCurator)
	courseRuns.state.ActiveRun = &active

	run, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err != nil {
		t.Fatalf("получить существующее прохождение: %v", err)
	}
	if run.Mode() != domain.CourseRunModeCurator {
		t.Fatalf("режим существующего запуска был изменён: %s", run.Mode())
	}
	if content.calls != 1 || courseRuns.createCalls != 0 || courseRuns.resumeCalls != 0 {
		t.Fatalf("snapshot читается перед транзакцией, существующий запуск не должен создаваться повторно")
	}
	if courseRuns.assignCoordinatorCalls != 1 ||
		courseRuns.assignedRunID != active.ID ||
		courseRuns.assignedCoordinatorStaff != 81 {
		t.Fatalf("проекция актуального куратора не синхронизирована")
	}
	if coordinators.calls != 1 {
		t.Fatalf("для активного curator-run нужно проверить назначение: calls=%d", coordinators.calls)
	}
}

func TestStartCourseRunReturnsDifferentActiveCourse(t *testing.T) {
	useCase, _, _, content, courseRuns, _ := newStartCourseRunFixture(t)
	active := courseRunState(t, 99, domain.CourseRunStatusInProgress, domain.CourseRunModeAI)
	courseRuns.state.ActiveRun = &active

	run, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if !errors.Is(err, ErrActiveCourse) {
		t.Fatalf("ожидалась ErrActiveCourse, получено %v", err)
	}
	if run.CourseID() != 99 || content.calls != 1 || courseRuns.createCalls != 0 {
		t.Fatalf("не сохранён контекст активного прохождения или выполнено лишнее создание")
	}
}

func TestStartCourseRunResumesPausedRunWithSavedMode(t *testing.T) {
	useCase, _, _, content, courseRuns, coordinators := newStartCourseRunFixture(t)
	paused := courseRunState(t, 17, domain.CourseRunStatusPaused, domain.CourseRunModeCurator)
	courseRuns.state.PausedRun = &paused

	run, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err != nil {
		t.Fatalf("возобновить приостановленное прохождение: %v", err)
	}
	if run.Status() != domain.CourseRunStatusInProgress || run.Mode() != domain.CourseRunModeCurator {
		t.Fatalf("при возобновлении изменились статус или исходный режим: status=%s mode=%s",
			run.Status(), run.Mode())
	}
	if courseRuns.resumeCalls != 1 || courseRuns.createCalls != 0 || content.calls != 1 {
		t.Fatalf("неверный путь восстановления: resume=%d create=%d content=%d",
			courseRuns.resumeCalls, courseRuns.createCalls, content.calls)
	}
	if courseRuns.resumedRun.RunNumber() != paused.RunNumber || courseRuns.resumedStaff != 81 {
		t.Fatalf("не сохранены исходный номер запуска или curator projection")
	}
	if coordinators.calls != 1 {
		t.Fatalf("ожидалось одно обращение к Mentorship, получено %d", coordinators.calls)
	}
}

func TestStartCourseRunResumesSupersededRunWithoutReplacingSnapshot(t *testing.T) {
	useCase, _, _, content, courseRuns, _ := newStartCourseRunFixture(t)
	superseded := courseRunState(t, 17, domain.CourseRunStatusSuperseded, domain.CourseRunModeAI)
	courseRuns.state.SupersededRun = &superseded

	run, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "curator",
	})
	if err != nil {
		t.Fatalf("возобновить superseded прохождение: %v", err)
	}
	if run.Status() != domain.CourseRunStatusInProgress || run.Mode() != domain.CourseRunModeAI {
		t.Fatalf("superseded run должен восстановить сохранённый статус и режим")
	}
	if courseRuns.resumeCalls != 1 || courseRuns.createCalls != 0 || content.calls != 1 {
		t.Fatalf("старый snapshot должен быть восстановлен без создания нового")
	}
	if run.Snapshot().Lessons()[0].LessonVersionID() != 401 {
		t.Fatalf("при восстановлении был заменён исходный lesson version")
	}
}

func TestStartCourseRunAppliesCuratorOnlyPolicyToNewRun(t *testing.T) {
	useCase, _, _, _, courseRuns, coordinators := newStartCourseRunFixture(t)
	courseRuns.state.CourseModePolicy = ports.CourseModePolicyCuratorOnly

	run, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err != nil {
		t.Fatalf("создать curator-only прохождение: %v", err)
	}
	if run.Mode() != domain.CourseRunModeCurator || courseRuns.createdStaff != 81 {
		t.Fatalf("curator_only policy не была применена: mode=%s staff=%d",
			run.Mode(), courseRuns.createdStaff)
	}
	if coordinators.calls != 1 || courseRuns.createCalls != 1 {
		t.Fatalf("назначение куратора и создание запуска должны быть выполнены по одному разу")
	}
}

func TestStartCourseRunRejectsUnmappedLegacyProgress(t *testing.T) {
	useCase, _, _, content, courseRuns, _ := newStartCourseRunFixture(t)
	courseRuns.state.HasUnmappedLegacyProgress = true

	_, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if !errors.Is(err, ErrLegacyProgress) {
		t.Fatalf("ожидалась ErrLegacyProgress, получено %v", err)
	}
	if content.calls != 1 || courseRuns.nextCalls != 0 || courseRuns.createCalls != 0 {
		t.Fatalf("при legacy progress snapshot не должен резервировать ID или создавать run")
	}
}

func TestStartCourseRunRejectsIncompletePublishedSnapshot(t *testing.T) {
	useCase, _, _, content, courseRuns, _ := newStartCourseRunFixture(t)
	content.snapshot.Lessons[0].QuestionCount = 0

	_, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if !errors.Is(err, ErrInvalidPublishedCourseSnapshot) {
		t.Fatalf("ожидалась ошибка неполного snapshot, получено %v", err)
	}
	if courseRuns.nextCalls != 0 || courseRuns.createCalls != 0 {
		t.Fatalf("неполный snapshot не должен резервировать ID или создавать run")
	}
}

func TestStartCourseRunDoesNotCreateWhenCuratorIsUnavailable(t *testing.T) {
	useCase, _, _, _, courseRuns, coordinators := newStartCourseRunFixture(t)
	coordinators.err = ports.ErrNoCourseCoordinator

	_, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "curator",
	})
	if !errors.Is(err, ErrNoCurator) {
		t.Fatalf("ожидалась ErrNoCurator, получено %v", err)
	}
	if courseRuns.createCalls != 0 {
		t.Fatalf("прохождение не должно создаваться без куратора")
	}
}

func TestStartCourseRunChecksStudentBeforeLoadingRunState(t *testing.T) {
	useCase, _, students, content, courseRuns, _ := newStartCourseRunFixture(t)
	students.err = errors.New("student is inactive")

	_, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err == nil {
		t.Fatal("ожидалась ошибка неактивного ученика")
	}
	if courseRuns.loadCalls != 0 || content.calls != 1 {
		t.Fatalf("после отказа Identity persistence state не должна загружаться")
	}
}

func TestStartCourseRunPropagatesTransactionFailure(t *testing.T) {
	useCase, transactions, _, _, courseRuns, _ := newStartCourseRunFixture(t)
	transactions.err = errors.New("database transaction unavailable")

	_, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err == nil {
		t.Fatal("ожидалась ошибка transaction runner")
	}
	if courseRuns.loadCalls != 0 {
		t.Fatalf("при ошибке открытия транзакции repository не должен вызываться")
	}
}

func TestStartCourseRunRejectsDuplicatePublishedLessonVersions(t *testing.T) {
	useCase, _, _, content, courseRuns, _ := newStartCourseRunFixture(t)
	content.snapshot.Lessons[1].LessonVersionID = content.snapshot.Lessons[0].LessonVersionID

	_, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if !errors.Is(err, ErrInvalidPublishedCourseSnapshot) {
		t.Fatalf("ожидалась ошибка duplicate lesson version, получено %v", err)
	}
	if courseRuns.createCalls != 0 {
		t.Fatalf("snapshot с повторяющейся версией не должен быть сохранён")
	}
}

func TestStartCourseRunRejectsCompletedRunInActiveSlot(t *testing.T) {
	useCase, _, _, _, courseRuns, _ := newStartCourseRunFixture(t)
	active := courseRunState(t, 17, domain.CourseRunStatusCompleted, domain.CourseRunModeAI)
	courseRuns.state.ActiveRun = &active

	_, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if !errors.Is(err, ErrInvalidCourseRunStartState) {
		t.Fatalf("ожидалась ошибка неконсистентного start state, получено %v", err)
	}
	if courseRuns.createCalls != 0 || courseRuns.resumeCalls != 0 {
		t.Fatalf("неконсистентный active state не должен приводить к записи")
	}
}

func TestStartCourseRunActivatesAwaitingCuratorRunAfterAssignment(t *testing.T) {
	useCase, _, _, _, courseRuns, coordinators := newStartCourseRunFixture(t)
	active := courseRunState(t, 17, domain.CourseRunStatusAwaitingCurator, domain.CourseRunModeCurator)
	courseRuns.state.ActiveRun = &active

	run, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err != nil {
		t.Fatalf("назначить куратора для ожидающего прохождения: %v", err)
	}
	if run.Status() != domain.CourseRunStatusInProgress {
		t.Fatalf("после назначения статус должен стать in_progress, получено %s", run.Status())
	}
	if coordinators.calls != 1 || courseRuns.assignCoordinatorCalls != 1 {
		t.Fatalf("ожидалось одно назначение и одно обновление проекции")
	}
	if courseRuns.assignedRunID != active.ID {
		t.Fatalf("обновлена проекция не того запуска")
	}
}

func TestStartCourseRunPropagatesCoordinatorProjectionFailure(t *testing.T) {
	useCase, _, _, _, courseRuns, _ := newStartCourseRunFixture(t)
	active := courseRunState(t, 17, domain.CourseRunStatusInProgress, domain.CourseRunModeCurator)
	courseRuns.state.ActiveRun = &active
	courseRuns.assignCoordinatorErr = errors.New("coordinator projection update failed")

	_, err := useCase.Execute(context.Background(), StartCourseRunCommand{
		StudentID: 7,
		CourseID:  17,
		Mode:      "ai",
	})
	if err == nil {
		t.Fatal("ожидалась ошибка обновления проекции куратора")
	}
}
