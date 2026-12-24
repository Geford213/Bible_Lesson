// Package application coordinates Learning use cases through Domain and Ports.
package application

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

var errCourseSnapshotRequired = errors.New("learning: published course snapshot must be loaded before starting a new run")

// StartCourseRunCommand contains the student's requested course and mode.
// The requested mode is considered only when a new run must be created.
type StartCourseRunCommand struct {
	StudentID     domain.StudentID
	CourseID      domain.CourseID
	RequestedMode domain.CourseRunMode
}

// StartCourseRunService coordinates restoration and creation of course runs.
// Content is read before the write UoW; identity, Learning and Mentorship
// operations then participate in one student-scoped transaction. Mentorship
// coordinates any required Conversations changes inside that same UoW.
type StartCourseRunService struct {
	uow            ports.StudentUnitOfWork
	activeStudents ports.ActiveStudentReader
	students       ports.StudentAccessChecker
	runs           ports.CourseRunStore
	policies       ports.CourseModePolicyReader
	snapshots      ports.PublishedCourseSnapshotReader
	coordinators   ports.CourseCoordinatorAssigner
}

func NewStartCourseRunService(
	uow ports.StudentUnitOfWork,
	activeStudents ports.ActiveStudentReader,
	students ports.StudentAccessChecker,
	runs ports.CourseRunStore,
	policies ports.CourseModePolicyReader,
	snapshots ports.PublishedCourseSnapshotReader,
	coordinators ports.CourseCoordinatorAssigner,
) *StartCourseRunService {
	return &StartCourseRunService{
		uow:            uow,
		activeStudents: activeStudents,
		students:       students,
		runs:           runs,
		policies:       policies,
		snapshots:      snapshots,
		coordinators:   coordinators,
	}
}

// Start returns an existing run before resolving the latest published content.
// For a new run, it loads the complete Content Catalog snapshot first, then
// coordinates Learning and Mentorship state in one shared UoW. Mentorship owns
// the related Conversations assignment operation.
func (s *StartCourseRunService) Start(
	ctx context.Context,
	command StartCourseRunCommand,
) (domain.CourseRun, error) {
	if s == nil || s.uow == nil || s.activeStudents == nil || s.students == nil || s.runs == nil ||
		s.policies == nil || s.snapshots == nil || s.coordinators == nil {
		return domain.CourseRun{}, domain.ErrInvalidState
	}
	if !command.StudentID.IsValid() || !command.CourseID.IsValid() {
		return domain.CourseRun{}, domain.ErrInvalidIdentifier
	}
	if !command.RequestedMode.IsValid() {
		return domain.CourseRun{}, domain.ErrInvalidCourseRunMode
	}
	if err := s.activeStudents.CheckActiveStudent(ctx, command.StudentID); err != nil {
		return domain.CourseRun{}, err
	}

	// These read-only preflight checks avoid resolving today's catalog snapshot
	// when an existing run can be resumed. The same state is rechecked under the
	// student lock in the UoW before any write occurs.
	_, err := s.runs.FindCurrentForStudent(ctx, command.StudentID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.CourseRun{}, err
	}
	hasCandidate := err == nil
	if !hasCandidate {
		_, lookupErr := s.runs.FindSupersededForCourse(ctx, command.StudentID, command.CourseID)
		if lookupErr == nil {
			hasCandidate = true
		} else if !errors.Is(lookupErr, domain.ErrNotFound) {
			return domain.CourseRun{}, lookupErr
		}
	}

	var snapshot *domain.CourseRunSnapshot
	if !hasCandidate {
		loaded, loadErr := s.loadPublishedSnapshot(ctx, command.CourseID)
		if loadErr != nil {
			return domain.CourseRun{}, loadErr
		}
		snapshot = &loaded
	}

	var result domain.CourseRun
	runErr := s.uow.WithinStudent(ctx, command.StudentID, func(txCtx context.Context) error {
		return s.startInsideUnitOfWork(txCtx, command, snapshot, &result)
	})
	if errors.Is(runErr, errCourseSnapshotRequired) {
		// A run observed during preflight may have completed before this UoW
		// acquired the student lock. The first UoW performed no writes and has
		// been rolled back; resolve current content outside the transaction.
		loaded, loadErr := s.loadPublishedSnapshot(ctx, command.CourseID)
		if loadErr != nil {
			return domain.CourseRun{}, loadErr
		}
		snapshot = &loaded
		result = domain.CourseRun{}
		runErr = s.uow.WithinStudent(ctx, command.StudentID, func(txCtx context.Context) error {
			return s.startInsideUnitOfWork(txCtx, command, snapshot, &result)
		})
	}
	if runErr != nil {
		if result.ID().IsValid() && (errors.Is(runErr, domain.ErrActiveCourse) || errors.Is(runErr, domain.ErrNoCurator)) {
			return result, runErr
		}
		return domain.CourseRun{}, runErr
	}
	return result, nil
}

func (s *StartCourseRunService) startInsideUnitOfWork(
	txCtx context.Context,
	command StartCourseRunCommand,
	snapshot *domain.CourseRunSnapshot,
	result *domain.CourseRun,
) error {
	if err := s.students.EnsureActiveStudent(txCtx, command.StudentID); err != nil {
		return err
	}
	current, err := s.runs.FindCurrentForStudent(txCtx, command.StudentID)
	if err == nil {
		return s.restoreCurrent(txCtx, command, current, result)
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	superseded, err := s.runs.FindSupersededForCourse(txCtx, command.StudentID, command.CourseID)
	if err == nil {
		return s.resumeExisting(txCtx, command.StudentID, superseded, result)
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if legacyReader, ok := s.runs.(ports.UnmappedLegacyProgressReader); ok {
		hasUnmappedProgress, err := legacyReader.HasUnmappedLegacyProgress(txCtx, command.StudentID)
		if err != nil {
			return err
		}
		if hasUnmappedProgress {
			return domain.ErrLegacyProgress
		}
	}
	if snapshot == nil {
		return errCourseSnapshotRequired
	}

	policy, err := s.policies.GetCourseModePolicy(txCtx, command.StudentID)
	if err != nil {
		return err
	}
	effectiveMode, err := policy.EffectiveMode(command.RequestedMode)
	if err != nil {
		return err
	}
	var curatorStaffID *int64
	if effectiveMode == domain.CourseRunModeCurator {
		curatorStaffID, err = s.ensureCoordinator(txCtx, command.StudentID)
		if err != nil {
			return err
		}
	}
	createdState, err := s.runs.Create(txCtx, ports.CreateCourseRun{
		StudentID: command.StudentID, CourseID: command.CourseID, Mode: effectiveMode,
		CuratorStaffID: curatorStaffID, Lessons: snapshot.Lessons(),
	})
	if err != nil {
		return err
	}
	created, err := restoreOwnedRun(createdState, command.StudentID)
	if err != nil {
		return err
	}
	if created.CourseID() != command.CourseID || created.Mode() != effectiveMode ||
		created.Status() != domain.CourseRunStatusInProgress || !sameSnapshot(created.Snapshot(), *snapshot) {
		return domain.ErrInvalidState
	}
	*result = created
	return nil
}

func (s *StartCourseRunService) restoreCurrent(
	txCtx context.Context,
	command StartCourseRunCommand,
	state domain.CourseRunState,
	result *domain.CourseRun,
) error {
	run, err := restoreOwnedRun(state, command.StudentID)
	if err != nil {
		return err
	}
	if run.CourseID() != command.CourseID {
		*result = run
		return domain.ErrActiveCourse
	}
	if run.Status() == domain.CourseRunStatusPaused {
		return s.resumeExisting(txCtx, command.StudentID, state, result)
	}
	if run.Status() != domain.CourseRunStatusInProgress && run.Status() != domain.CourseRunStatusAwaitingCurator {
		return domain.ErrInvalidState
	}
	if run.Mode() != domain.CourseRunModeCurator {
		*result = run
		return nil
	}

	curatorStaffID, err := s.ensureCoordinator(txCtx, command.StudentID)
	if err != nil {
		*result = run
		return err
	}
	updatedState, err := s.runs.UpdateCuratorReference(txCtx, command.StudentID, run.ID(), *curatorStaffID)
	if err != nil {
		*result = run
		return err
	}
	updated, err := restoreOwnedRun(updatedState, command.StudentID)
	if err != nil {
		return err
	}
	if !sameRunSelection(run, updated) {
		return domain.ErrInvalidState
	}
	if updated.Status() != domain.CourseRunStatusInProgress && updated.Status() != domain.CourseRunStatusAwaitingCurator {
		return domain.ErrInvalidState
	}
	*result = updated
	return nil
}

func (s *StartCourseRunService) resumeExisting(
	txCtx context.Context,
	studentID domain.StudentID,
	state domain.CourseRunState,
	result *domain.CourseRun,
) error {
	original, err := restoreOwnedRun(state, studentID)
	if err != nil {
		return err
	}
	if original.Status() != domain.CourseRunStatusPaused && original.Status() != domain.CourseRunStatusSuperseded {
		return domain.ErrInvalidState
	}
	var curatorStaffID *int64
	if original.Mode() == domain.CourseRunModeCurator {
		curatorStaffID, err = s.ensureCoordinator(txCtx, studentID)
		if err != nil {
			*result = original
			return err
		}
	}
	resumedState, err := s.runs.Resume(txCtx, studentID, original.ID(), curatorStaffID)
	if err != nil {
		return err
	}
	resumed, err := restoreOwnedRun(resumedState, studentID)
	if err != nil {
		return err
	}
	if !sameRunSelection(original, resumed) {
		return domain.ErrInvalidState
	}
	if resumed.Status() != domain.CourseRunStatusInProgress {
		return domain.ErrInvalidState
	}
	*result = resumed
	return nil
}

func (s *StartCourseRunService) ensureCoordinator(
	txCtx context.Context,
	studentID domain.StudentID,
) (*int64, error) {
	coordinator, err := s.coordinators.EnsureCourseCoordinator(txCtx, studentID)
	if err != nil {
		return nil, err
	}
	if coordinator.StaffID <= 0 {
		return nil, domain.ErrInvalidState
	}
	staffID := coordinator.StaffID
	return &staffID, nil
}

func (s *StartCourseRunService) loadPublishedSnapshot(
	ctx context.Context,
	courseID domain.CourseID,
) (domain.CourseRunSnapshot, error) {
	lessons, err := s.snapshots.GetPublishedCourseSnapshot(ctx, courseID)
	if err != nil {
		return domain.CourseRunSnapshot{}, err
	}
	return domain.NewCourseRunSnapshot(lessons)
}

// OpenCourseRunLessonService applies the stored snapshot's sequential-access
// rule before an adapter starts or resumes the corresponding lesson enrollment.
type OpenCourseRunLessonService struct {
	students ports.ActiveStudentReader
	runs     ports.CourseRunStore
}

func NewOpenCourseRunLessonService(
	students ports.ActiveStudentReader,
	runs ports.CourseRunStore,
) *OpenCourseRunLessonService {
	return &OpenCourseRunLessonService{students: students, runs: runs}
}

// GetOpenableLesson returns the exact snapshot entry that may be opened. It
// never queries the latest published catalog and never mutates lesson progress.
func (s *OpenCourseRunLessonService) GetOpenableLesson(
	ctx context.Context,
	studentID domain.StudentID,
	courseRunID domain.CourseRunID,
	lessonID domain.LessonID,
) (domain.CourseRunLesson, error) {
	if s == nil || s.students == nil || s.runs == nil {
		return domain.CourseRunLesson{}, domain.ErrInvalidState
	}
	if !studentID.IsValid() || !courseRunID.IsValid() || !lessonID.IsValid() {
		return domain.CourseRunLesson{}, domain.ErrInvalidIdentifier
	}
	if err := s.students.CheckActiveStudent(ctx, studentID); err != nil {
		return domain.CourseRunLesson{}, err
	}
	state, err := s.runs.GetForStudent(ctx, studentID, courseRunID)
	if err != nil {
		return domain.CourseRunLesson{}, err
	}
	run, err := restoreOwnedRun(state, studentID)
	if err != nil {
		return domain.CourseRunLesson{}, err
	}
	statuses, err := s.runs.ListLessonStatuses(ctx, studentID, courseRunID)
	if err != nil {
		return domain.CourseRunLesson{}, err
	}
	if err := run.CanOpenLesson(lessonID, statuses); err != nil {
		return domain.CourseRunLesson{}, err
	}
	lesson, exists := run.Snapshot().Lesson(lessonID)
	if !exists {
		return domain.CourseRunLesson{}, domain.ErrLessonNotInSnapshot
	}
	return lesson, nil
}

func restoreOwnedRun(state domain.CourseRunState, studentID domain.StudentID) (domain.CourseRun, error) {
	run, err := domain.RestoreCourseRun(state)
	if err != nil {
		return domain.CourseRun{}, err
	}
	if run.StudentID() != studentID {
		return domain.CourseRun{}, domain.ErrInvalidState
	}
	return run, nil
}

func sameRunSelection(before, after domain.CourseRun) bool {
	return before.ID() == after.ID() && before.StudentID() == after.StudentID() &&
		before.CourseID() == after.CourseID() && before.RunNumber() == after.RunNumber() &&
		before.Mode() == after.Mode() && sameSnapshot(before.Snapshot(), after.Snapshot())
}

func sameSnapshot(left, right domain.CourseRunSnapshot) bool {
	leftLessons := left.Lessons()
	rightLessons := right.Lessons()
	if len(leftLessons) != len(rightLessons) {
		return false
	}
	for index := range leftLessons {
		if leftLessons[index].LessonID() != rightLessons[index].LessonID() ||
			leftLessons[index].LessonVersionID() != rightLessons[index].LessonVersionID() ||
			leftLessons[index].Position() != rightLessons[index].Position() {
			return false
		}
	}
	return true
}
