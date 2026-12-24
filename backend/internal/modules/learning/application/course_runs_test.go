package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

type transactionMarker struct{}

type fakeLearningPorts struct {
	inUnitOfWork bool

	uowCalls       int
	commits        int
	rollbacks      int
	commitErr      error
	boundaryErrors []string

	studentErr       error
	lockedStudentErr error
	studentCalls     int
	activeCheckCalls int

	preflightCurrent    *domain.CourseRunState
	preflightSuperseded *domain.CourseRunState
	current             *domain.CourseRunState
	superseded          *domain.CourseRunState
	currentErr          error
	supersededErr       error

	byID     map[domain.CourseRunID]domain.CourseRunState
	statuses map[domain.LessonID]domain.CourseRunLessonStatus

	policy      domain.CourseModePolicy
	policyErr   error
	policyCalls int

	publishedLessons []domain.CourseRunLesson
	publishedErr     error
	publishedCalls   int

	coordinatorID    int64
	coordinatorErr   error
	coordinatorCalls int

	resumeCalls     int
	resumeCuratorID *int64
	updatedCurator  int
	createCalls     int
	createInput     *ports.CreateCourseRun
	createErr       error
}

func (f *fakeLearningPorts) WithinStudent(
	ctx context.Context,
	_ domain.StudentID,
	operation func(context.Context) error,
) error {
	f.uowCalls++
	f.inUnitOfWork = true
	err := operation(context.WithValue(ctx, transactionMarker{}, true))
	f.inUnitOfWork = false
	if err != nil {
		f.rollbacks++
		return err
	}
	if f.commitErr != nil {
		f.rollbacks++
		return f.commitErr
	}
	f.commits++
	return nil
}

func (f *fakeLearningPorts) requireUoW(ctx context.Context, operation string) {
	if !f.inUnitOfWork {
		f.boundaryErrors = append(f.boundaryErrors, operation+" called outside UoW")
	}
	if tx, ok := ctx.Value(transactionMarker{}).(bool); !ok || !tx {
		f.boundaryErrors = append(f.boundaryErrors, operation+" did not receive UoW context")
	}
}

func assertUoW(t *testing.T, f *fakeLearningPorts) {
	t.Helper()
	if len(f.boundaryErrors) != 0 {
		t.Fatalf("transaction-aware ports escaped the shared UoW: %v", f.boundaryErrors)
	}
}

func (f *fakeLearningPorts) CheckActiveStudent(_ context.Context, _ domain.StudentID) error {
	f.activeCheckCalls++
	return f.studentErr
}

func (f *fakeLearningPorts) EnsureActiveStudent(ctx context.Context, _ domain.StudentID) error {
	f.studentCalls++
	f.requireUoW(ctx, "EnsureActiveStudent")
	return f.lockedStudentErr
}

func (f *fakeLearningPorts) FindCurrentForStudent(ctx context.Context, _ domain.StudentID) (domain.CourseRunState, error) {
	candidate := f.preflightCurrent
	if f.inUnitOfWork {
		f.requireUoW(ctx, "FindCurrentForStudent")
		candidate = f.current
	}
	if f.currentErr != nil {
		return domain.CourseRunState{}, f.currentErr
	}
	if candidate == nil {
		return domain.CourseRunState{}, domain.ErrNotFound
	}
	return cloneState(*candidate), nil
}

func (f *fakeLearningPorts) FindSupersededForCourse(ctx context.Context, _ domain.StudentID, _ domain.CourseID) (domain.CourseRunState, error) {
	candidate := f.preflightSuperseded
	if f.inUnitOfWork {
		f.requireUoW(ctx, "FindSupersededForCourse")
		candidate = f.superseded
	}
	if f.supersededErr != nil {
		return domain.CourseRunState{}, f.supersededErr
	}
	if candidate == nil {
		return domain.CourseRunState{}, domain.ErrNotFound
	}
	return cloneState(*candidate), nil
}

func (f *fakeLearningPorts) GetCourseModePolicy(ctx context.Context, _ domain.StudentID) (domain.CourseModePolicy, error) {
	f.requireUoW(ctx, "GetCourseModePolicy")
	f.policyCalls++
	return f.policy, f.policyErr
}

func (f *fakeLearningPorts) GetPublishedCourseSnapshot(_ context.Context, _ domain.CourseID) ([]domain.CourseRunLesson, error) {
	if f.inUnitOfWork {
		f.boundaryErrors = append(f.boundaryErrors, "published snapshot read inside UoW")
	}
	f.publishedCalls++
	return append([]domain.CourseRunLesson(nil), f.publishedLessons...), f.publishedErr
}

func (f *fakeLearningPorts) EnsureCourseCoordinator(ctx context.Context, _ domain.StudentID) (ports.CourseCoordinator, error) {
	f.requireUoW(ctx, "EnsureCourseCoordinator")
	f.coordinatorCalls++
	if f.coordinatorErr != nil {
		return ports.CourseCoordinator{}, f.coordinatorErr
	}
	if f.coordinatorID == 0 {
		f.coordinatorID = 404
	}
	return ports.CourseCoordinator{StaffID: f.coordinatorID}, nil
}

func (f *fakeLearningPorts) Resume(
	ctx context.Context,
	_ domain.StudentID,
	runID domain.CourseRunID,
	curatorStaffID *int64,
) (domain.CourseRunState, error) {
	f.requireUoW(ctx, "Resume")
	f.resumeCalls++
	f.resumeCuratorID = cloneInt64(curatorStaffID)
	candidate := f.current
	if candidate == nil || candidate.ID != runID {
		candidate = f.superseded
	}
	if candidate == nil || candidate.ID != runID {
		return domain.CourseRunState{}, domain.ErrNotFound
	}
	resumed := cloneState(*candidate)
	resumed.Status = domain.CourseRunStatusInProgress
	f.current = &resumed
	f.superseded = nil
	return resumed, nil
}

func (f *fakeLearningPorts) UpdateCuratorReference(
	ctx context.Context,
	_ domain.StudentID,
	runID domain.CourseRunID,
	_ int64,
) (domain.CourseRunState, error) {
	f.requireUoW(ctx, "UpdateCuratorReference")
	f.updatedCurator++
	if f.current == nil || f.current.ID != runID {
		return domain.CourseRunState{}, domain.ErrNotFound
	}
	updated := cloneState(*f.current)
	if updated.Status == domain.CourseRunStatusAwaitingCurator {
		updated.Status = domain.CourseRunStatusInProgress
	}
	f.current = &updated
	return updated, nil
}

func (f *fakeLearningPorts) Create(ctx context.Context, command ports.CreateCourseRun) (domain.CourseRunState, error) {
	f.requireUoW(ctx, "Create")
	f.createCalls++
	copy := command
	copy.Lessons = append([]domain.CourseRunLesson(nil), command.Lessons...)
	copy.CuratorStaffID = cloneInt64(command.CuratorStaffID)
	f.createInput = &copy
	if f.createErr != nil {
		return domain.CourseRunState{}, f.createErr
	}
	created := domain.CourseRunState{
		ID: 100, StudentID: command.StudentID, CourseID: command.CourseID,
		RunNumber: 1, Mode: command.Mode, Status: domain.CourseRunStatusInProgress,
		Lessons: append([]domain.CourseRunLesson(nil), command.Lessons...),
	}
	f.current = &created
	return created, nil
}

func (f *fakeLearningPorts) GetForStudent(_ context.Context, studentID domain.StudentID, runID domain.CourseRunID) (domain.CourseRunState, error) {
	state, ok := f.byID[runID]
	if !ok || state.StudentID != studentID {
		return domain.CourseRunState{}, domain.ErrNotFound
	}
	return cloneState(state), nil
}

func (f *fakeLearningPorts) ListLessonStatuses(_ context.Context, _ domain.StudentID, _ domain.CourseRunID) (map[domain.LessonID]domain.CourseRunLessonStatus, error) {
	result := make(map[domain.LessonID]domain.CourseRunLessonStatus, len(f.statuses))
	for id, status := range f.statuses {
		result[id] = status
	}
	return result, nil
}

func cloneState(state domain.CourseRunState) domain.CourseRunState {
	state.Lessons = append([]domain.CourseRunLesson(nil), state.Lessons...)
	return state
}

func cloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func runState(status domain.CourseRunStatus, mode domain.CourseRunMode, courseID int64) domain.CourseRunState {
	return domain.CourseRunState{
		ID: 90, StudentID: 7, CourseID: domain.CourseID(courseID), RunNumber: 2,
		Mode: mode, Status: status,
		Lessons: []domain.CourseRunLesson{runLesson(11, 101, 1), runLesson(22, 202, 2)},
	}
}

func runLesson(lessonID, versionID int64, position int) domain.CourseRunLesson {
	lesson, _ := domain.NewCourseRunLesson(domain.LessonID(lessonID), domain.LessonVersionID(versionID), domain.LessonPosition(position))
	return lesson
}

func newLesson(t *testing.T, lessonID, versionID int64, position int) domain.CourseRunLesson {
	t.Helper()
	lesson, err := domain.NewCourseRunLesson(domain.LessonID(lessonID), domain.LessonVersionID(versionID), domain.LessonPosition(position))
	if err != nil {
		t.Fatalf("create snapshot lesson: %v", err)
	}
	return lesson
}

func newService(fake *fakeLearningPorts) *StartCourseRunService {
	return NewStartCourseRunService(fake, fake, fake, fake, fake, fake, fake)
}

func startCommand(mode domain.CourseRunMode) StartCourseRunCommand {
	return StartCourseRunCommand{StudentID: 7, CourseID: 8, RequestedMode: mode}
}

func TestStartReactivatesAwaitingCuratorRunWithoutLoadingCurrentCatalog(t *testing.T) {
	current := runState(domain.CourseRunStatusAwaitingCurator, domain.CourseRunModeCurator, 8)
	fake := &fakeLearningPorts{current: &current, preflightCurrent: &current}

	run, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if err != nil {
		t.Fatalf("restore awaiting-curator run: %v", err)
	}
	if run.Mode() != domain.CourseRunModeCurator || run.Status() != domain.CourseRunStatusInProgress {
		t.Fatalf("stored mode/status changed unexpectedly: mode=%q status=%q", run.Mode(), run.Status())
	}
	if fake.publishedCalls != 0 || fake.policyCalls != 0 || fake.createCalls != 0 || fake.updatedCurator != 1 {
		t.Fatalf("existing run must not load a new snapshot or policy: snapshot=%d policy=%d create=%d update=%d",
			fake.publishedCalls, fake.policyCalls, fake.createCalls, fake.updatedCurator)
	}
	assertUoW(t, fake)
}

func TestStartRejectsAnotherActiveCourseAndReturnsItsRun(t *testing.T) {
	current := runState(domain.CourseRunStatusInProgress, domain.CourseRunModeAI, 99)
	fake := &fakeLearningPorts{current: &current, preflightCurrent: &current}

	run, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if !errors.Is(err, domain.ErrActiveCourse) {
		t.Fatalf("expected active-course conflict, got %v", err)
	}
	if run.ID() != current.ID || run.CourseID() != current.CourseID {
		t.Fatalf("active run was not returned: id=%d course=%d", run.ID(), run.CourseID())
	}
	if fake.createCalls != 0 || fake.commits != 0 || fake.rollbacks != 1 || fake.publishedCalls != 0 {
		t.Fatalf("conflicting request must not create or commit: create=%d commits=%d rollbacks=%d snapshot=%d",
			fake.createCalls, fake.commits, fake.rollbacks, fake.publishedCalls)
	}
}

func TestStartResumesPausedAndSupersededRunsWithSavedMode(t *testing.T) {
	tests := []struct {
		name       string
		status     domain.CourseRunStatus
		mode       domain.CourseRunMode
		superseded bool
	}{
		{"paused AI", domain.CourseRunStatusPaused, domain.CourseRunModeAI, false},
		{"superseded curator", domain.CourseRunStatusSuperseded, domain.CourseRunModeCurator, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stored := runState(test.status, test.mode, 8)
			fake := &fakeLearningPorts{}
			if test.superseded {
				fake.superseded, fake.preflightSuperseded = &stored, &stored
				fake.coordinatorID = 505
			} else {
				fake.current, fake.preflightCurrent = &stored, &stored
			}

			run, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
			if err != nil {
				t.Fatalf("resume saved run: %v", err)
			}
			if run.ID() != stored.ID || run.Mode() != stored.Mode || run.Status() != domain.CourseRunStatusInProgress || !sameSnapshot(run.Snapshot(), mustSnapshot(t, stored.Lessons)) {
				t.Fatalf("resume changed run identity/mode/snapshot: %+v", run)
			}
			if fake.resumeCalls != 1 || fake.policyCalls != 0 || fake.publishedCalls != 0 || fake.createCalls != 0 {
				t.Fatalf("existing run must resume without new policy/catalog: resume=%d policy=%d snapshot=%d create=%d",
					fake.resumeCalls, fake.policyCalls, fake.publishedCalls, fake.createCalls)
			}
			if test.mode == domain.CourseRunModeCurator {
				if fake.resumeCuratorID == nil || *fake.resumeCuratorID != 505 || fake.coordinatorCalls != 1 {
					t.Fatalf("curator run must retain curator workflow: curator=%v calls=%d", fake.resumeCuratorID, fake.coordinatorCalls)
				}
			} else if fake.resumeCuratorID != nil || fake.coordinatorCalls != 0 {
				t.Fatalf("AI run must not receive curator: curator=%v calls=%d", fake.resumeCuratorID, fake.coordinatorCalls)
			}
			assertUoW(t, fake)
		})
	}
}

func TestStartAppliesCuratorOnlyPolicyToNewRunAndPersistsOrderedSnapshot(t *testing.T) {
	fake := &fakeLearningPorts{
		policy:        domain.CourseModePolicyCuratorOnly,
		coordinatorID: 600,
		publishedLessons: []domain.CourseRunLesson{
			newLesson(t, 22, 202, 2),
			newLesson(t, 11, 101, 1),
		},
	}

	run, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if err != nil {
		t.Fatalf("create curator-only run: %v", err)
	}
	if run.Mode() != domain.CourseRunModeCurator || fake.createInput == nil || fake.createInput.Mode != domain.CourseRunModeCurator {
		t.Fatalf("curator-only policy not applied: mode=%q request=%+v", run.Mode(), fake.createInput)
	}
	if fake.createInput.CuratorStaffID == nil || *fake.createInput.CuratorStaffID != 600 {
		t.Fatalf("coordinator projection not included in Learning command: %+v", fake.createInput)
	}
	if len(fake.createInput.Lessons) != 2 || fake.createInput.Lessons[0].LessonID() != 11 || fake.createInput.Lessons[1].LessonID() != 22 {
		t.Fatalf("snapshot must be stored in position order: %+v", fake.createInput.Lessons)
	}
	if fake.uowCalls != 1 || fake.commits != 1 || fake.rollbacks != 0 {
		t.Fatalf("expected one committed student UoW: calls=%d commits=%d rollbacks=%d", fake.uowCalls, fake.commits, fake.rollbacks)
	}
	assertUoW(t, fake)
}

func TestStartCreatesAIWithoutCoordinator(t *testing.T) {
	fake := &fakeLearningPorts{
		policy:           domain.CourseModePolicyChoice,
		publishedLessons: []domain.CourseRunLesson{newLesson(t, 11, 101, 1)},
	}
	run, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if err != nil {
		t.Fatalf("create AI run: %v", err)
	}
	if run.Mode() != domain.CourseRunModeAI || fake.coordinatorCalls != 0 || fake.createInput == nil || fake.createInput.CuratorStaffID != nil {
		t.Fatalf("AI run unexpectedly got curator: mode=%q calls=%d input=%+v", run.Mode(), fake.coordinatorCalls, fake.createInput)
	}
	assertUoW(t, fake)
}

func TestStartRejectsEmptySnapshotBeforeOpeningUoW(t *testing.T) {
	fake := &fakeLearningPorts{policy: domain.CourseModePolicyChoice}
	_, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if !errors.Is(err, domain.ErrEmptyCourseRunSnapshot) {
		t.Fatalf("empty published snapshot must be rejected, got %v", err)
	}
	if fake.uowCalls != 0 || fake.createCalls != 0 {
		t.Fatalf("invalid snapshot must not open UoW or persist: uow=%d create=%d", fake.uowCalls, fake.createCalls)
	}
}

func TestStartRollsBackWhenCuratorIsUnavailable(t *testing.T) {
	fake := &fakeLearningPorts{
		policy:           domain.CourseModePolicyChoice,
		coordinatorErr:   domain.ErrNoCurator,
		publishedLessons: []domain.CourseRunLesson{newLesson(t, 11, 101, 1)},
	}
	_, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeCurator))
	if !errors.Is(err, domain.ErrNoCurator) {
		t.Fatalf("missing curator must reject start, got %v", err)
	}
	if fake.createCalls != 0 || fake.commits != 0 || fake.rollbacks != 1 {
		t.Fatalf("no-curator start must persist nothing: create=%d commits=%d rollbacks=%d", fake.createCalls, fake.commits, fake.rollbacks)
	}
	assertUoW(t, fake)
}

func TestStartRollsBackCuratorWorkWhenSnapshotPersistenceFails(t *testing.T) {
	fake := &fakeLearningPorts{
		policy:           domain.CourseModePolicyChoice,
		coordinatorID:    601,
		createErr:        errors.New("snapshot insert failed"),
		publishedLessons: []domain.CourseRunLesson{newLesson(t, 11, 101, 1)},
	}
	_, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeCurator))
	if err == nil || err.Error() != "snapshot insert failed" {
		t.Fatalf("expected snapshot persistence failure, got %v", err)
	}
	if fake.coordinatorCalls != 1 || fake.createCalls != 1 || fake.commits != 0 || fake.rollbacks != 1 {
		t.Fatalf("coordinator and run must roll back together: coordinator=%d create=%d commits=%d rollbacks=%d",
			fake.coordinatorCalls, fake.createCalls, fake.commits, fake.rollbacks)
	}
	assertUoW(t, fake)
}

func TestStartReturnsUnitOfWorkCommitFailure(t *testing.T) {
	commitErr := errors.New("commit failed")
	fake := &fakeLearningPorts{
		policy:           domain.CourseModePolicyChoice,
		commitErr:        commitErr,
		publishedLessons: []domain.CourseRunLesson{newLesson(t, 11, 101, 1)},
	}
	_, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if !errors.Is(err, commitErr) || fake.commits != 0 || fake.rollbacks != 1 {
		t.Fatalf("commit failure must be surfaced and not reported as success: err=%v commits=%d rollbacks=%d", err, fake.commits, fake.rollbacks)
	}
}

func TestStartReloadsPublishedSnapshotWhenPreflightRunDisappears(t *testing.T) {
	preflight := runState(domain.CourseRunStatusInProgress, domain.CourseRunModeAI, 8)
	fake := &fakeLearningPorts{
		preflightCurrent: &preflight,
		policy:           domain.CourseModePolicyChoice,
		publishedLessons: []domain.CourseRunLesson{newLesson(t, 11, 101, 1)},
	}
	run, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if err != nil {
		t.Fatalf("start after preflight state disappeared: %v", err)
	}
	if run.CourseID() != 8 || fake.uowCalls != 2 || fake.rollbacks != 1 || fake.commits != 1 || fake.publishedCalls != 1 {
		t.Fatalf("expected read-only rollback then snapshot/create: course=%d uow=%d rollbacks=%d commits=%d reads=%d",
			run.CourseID(), fake.uowCalls, fake.rollbacks, fake.commits, fake.publishedCalls)
	}
}

func TestStartRejectsInactiveStudentAndInvalidCommand(t *testing.T) {
	inactive := &fakeLearningPorts{studentErr: domain.ErrStudentInactive}
	_, err := newService(inactive).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if !errors.Is(err, domain.ErrStudentInactive) {
		t.Fatalf("inactive student must be rejected in UoW, got %v", err)
	}

	invalid := &fakeLearningPorts{}
	if _, err := newService(invalid).Start(context.Background(), StartCourseRunCommand{StudentID: 0, CourseID: 8, RequestedMode: domain.CourseRunModeAI}); !errors.Is(err, domain.ErrInvalidIdentifier) {
		t.Fatalf("invalid student ID must be rejected, got %v", err)
	}
	if _, err := newService(invalid).Start(context.Background(), StartCourseRunCommand{StudentID: 7, CourseID: 8, RequestedMode: "unknown"}); !errors.Is(err, domain.ErrInvalidCourseRunMode) {
		t.Fatalf("invalid mode must be rejected, got %v", err)
	}
	if invalid.uowCalls != 0 || invalid.publishedCalls != 0 {
		t.Fatalf("invalid command must be rejected before external reads: uow=%d snapshots=%d", invalid.uowCalls, invalid.publishedCalls)
	}
}

func TestStartRechecksStudentInsideUnitOfWork(t *testing.T) {
	fake := &fakeLearningPorts{
		policy:           domain.CourseModePolicyChoice,
		lockedStudentErr: domain.ErrStudentInactive,
		publishedLessons: []domain.CourseRunLesson{newLesson(t, 11, 101, 1)},
	}
	_, err := newService(fake).Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if !errors.Is(err, domain.ErrStudentInactive) {
		t.Fatalf("student deactivated after preflight must be rejected under lock, got %v", err)
	}
	if fake.activeCheckCalls != 1 || fake.studentCalls != 1 || fake.createCalls != 0 || fake.rollbacks != 1 {
		t.Fatalf("locked identity check must prevent persistence: preflight=%d locked=%d create=%d rollbacks=%d",
			fake.activeCheckCalls, fake.studentCalls, fake.createCalls, fake.rollbacks)
	}
}

func TestOpenCourseRunLessonUsesStoredSnapshotAndEnforcesSequence(t *testing.T) {
	stored := runState(domain.CourseRunStatusInProgress, domain.CourseRunModeAI, 8)
	fake := &fakeLearningPorts{
		byID:     map[domain.CourseRunID]domain.CourseRunState{stored.ID: stored},
		statuses: map[domain.LessonID]domain.CourseRunLessonStatus{11: domain.CourseRunLessonStatusInProgress},
	}
	service := NewOpenCourseRunLessonService(fake, fake)

	first, err := service.GetOpenableLesson(context.Background(), 7, 90, 11)
	if err != nil || first.LessonVersionID() != 101 {
		t.Fatalf("first lesson must open from its frozen version: lesson=%+v err=%v", first, err)
	}
	if _, err := service.GetOpenableLesson(context.Background(), 7, 90, 22); !errors.Is(err, domain.ErrPreviousLessonIncomplete) {
		t.Fatalf("second lesson must remain locked: %v", err)
	}
	fake.statuses[11] = domain.CourseRunLessonStatusCompleted
	next, err := service.GetOpenableLesson(context.Background(), 7, 90, 22)
	if err != nil || next.LessonVersionID() != 202 {
		t.Fatalf("second lesson must open after previous completion: lesson=%+v err=%v", next, err)
	}
}

func TestOpenCourseRunLessonRejectsPausedRunAndUnknownLesson(t *testing.T) {
	paused := runState(domain.CourseRunStatusPaused, domain.CourseRunModeAI, 8)
	fake := &fakeLearningPorts{byID: map[domain.CourseRunID]domain.CourseRunState{paused.ID: paused}}
	service := NewOpenCourseRunLessonService(fake, fake)
	if _, err := service.GetOpenableLesson(context.Background(), 7, 90, 11); !errors.Is(err, domain.ErrCourseRunNotInProgress) {
		t.Fatalf("paused course run must not open lessons, got %v", err)
	}
	inProgress := runState(domain.CourseRunStatusInProgress, domain.CourseRunModeAI, 8)
	fake.byID[inProgress.ID] = inProgress
	if _, err := service.GetOpenableLesson(context.Background(), 7, 90, 33); !errors.Is(err, domain.ErrLessonNotInSnapshot) {
		t.Fatalf("lesson outside snapshot must be rejected, got %v", err)
	}
}

func mustSnapshot(t *testing.T, lessons []domain.CourseRunLesson) domain.CourseRunSnapshot {
	t.Helper()
	snapshot, err := domain.NewCourseRunSnapshot(lessons)
	if err != nil {
		t.Fatalf("build snapshot: %v", err)
	}
	return snapshot
}

func ptrState(state domain.CourseRunState) *domain.CourseRunState { return &state }


type legacyProgressLearningPorts struct {
	*fakeLearningPorts
	unmapped bool
	calls    int
}

func (f *legacyProgressLearningPorts) HasUnmappedLegacyProgress(
	ctx context.Context,
	_ domain.StudentID,
) (bool, error) {
	f.calls++
	f.fakeLearningPorts.requireUoW(ctx, "HasUnmappedLegacyProgress")
	return f.unmapped, nil
}

func TestStartRejectsUnmappedLegacyProgressBeforeCreatingRun(t *testing.T) {
	base := &fakeLearningPorts{
		policy:           domain.CourseModePolicyChoice,
		publishedLessons: []domain.CourseRunLesson{newLesson(t, 11, 101, 1)},
	}
	fake := &legacyProgressLearningPorts{fakeLearningPorts: base, unmapped: true}
	service := NewStartCourseRunService(fake, fake, fake, fake, fake, fake, fake)

	_, err := service.Start(context.Background(), startCommand(domain.CourseRunModeAI))
	if !errors.Is(err, domain.ErrLegacyProgress) {
		t.Fatalf("unmapped legacy progress must be rejected, got %v", err)
	}
	if fake.calls != 1 || base.createCalls != 0 || base.policyCalls != 0 ||
		base.commits != 0 || base.rollbacks != 1 {
		t.Fatalf("legacy guard must abort before policy/create: guard=%d create=%d policy=%d commits=%d rollbacks=%d",
			fake.calls, base.createCalls, base.policyCalls, base.commits, base.rollbacks)
	}
	assertUoW(t, base)
}
