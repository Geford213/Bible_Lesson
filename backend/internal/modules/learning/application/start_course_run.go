package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

// StartCourseRunCommand contains the identifiers and requested mode received
// from an inbound adapter. The mode is applied only to a newly-created run.
type StartCourseRunCommand struct {
	StudentID int64
	CourseID  int64
	Mode      string
}

// StartCourseRun coordinates creation or restoration of one Learning course
// run. Persistence and cross-module participants are supplied through ports;
// this use case never imports PostgreSQL, Content Catalog internals, or
// Mentorship internals.
type StartCourseRun struct {
	transactions ports.StudentTransactionRunner
	students     ports.StudentAccess
	content      ports.PublishedCourseRunSnapshotReader
	courseRuns   ports.CourseRunRepository
	coordinators ports.CourseCoordinator
}

type StartCourseRunDependencies struct {
	Transactions ports.StudentTransactionRunner
	Students     ports.StudentAccess
	Content      ports.PublishedCourseRunSnapshotReader
	CourseRuns   ports.CourseRunRepository
	Coordinators ports.CourseCoordinator
}

func NewStartCourseRun(dependencies StartCourseRunDependencies) (*StartCourseRun, error) {
	if dependencies.Transactions == nil ||
		dependencies.Students == nil ||
		dependencies.Content == nil ||
		dependencies.CourseRuns == nil ||
		dependencies.Coordinators == nil {
		return nil, ErrMissingDependency
	}

	return &StartCourseRun{
		transactions: dependencies.Transactions,
		students:     dependencies.Students,
		content:      dependencies.Content,
		courseRuns:   dependencies.CourseRuns,
		coordinators: dependencies.Coordinators,
	}, nil
}

// Execute returns an existing run when the student already has one for the
// requested course. A run for another course is returned together with
// ErrActiveCourse, allowing inbound adapters to preserve the current progress
// response without reaching into Learning persistence.
//
// All Learning and transaction-aware peer-module writes performed by the
// callback share one student-scoped transaction. The content snapshot reader
// performs its own consistent read through Content Catalog's public API; only
// the exact immutable lesson-version IDs returned by that call are persisted.
func (useCase *StartCourseRun) Execute(
	ctx context.Context,
	command StartCourseRunCommand,
) (domain.CourseRun, error) {
	if useCase == nil {
		return domain.CourseRun{}, ErrMissingDependency
	}

	studentID, err := domain.NewStudentID(command.StudentID)
	if err != nil {
		return domain.CourseRun{}, err
	}
	courseID, err := domain.NewCourseID(command.CourseID)
	if err != nil {
		return domain.CourseRun{}, err
	}
	requestedMode, err := domain.ParseCourseRunMode(command.Mode)
	if err != nil {
		return domain.CourseRun{}, err
	}

	// Content Catalog returns one internally consistent publication snapshot.
	// Read and validate it before opening the student transaction so runtime
	// row locks are held only while checking identity/run state and writing.
	publishedSnapshot, snapshotReadErr := useCase.content.GetPublishedCourseRunSnapshot(ctx, courseID)
	var snapshotLessons []domain.CourseRunLesson
	var snapshotValidationErr error
	if snapshotReadErr == nil {
		snapshotLessons, snapshotValidationErr = buildCourseRunLessons(publishedSnapshot, courseID)
	}

	var result domain.CourseRun
	var deferredError error

	err = useCase.transactions.WithinStudent(ctx, studentID, func(transactionContext context.Context) error {
		if err := useCase.students.RequireActiveStudent(transactionContext, studentID); err != nil {
			return err
		}

		state, err := useCase.courseRuns.LoadStartState(transactionContext, studentID, courseID)
		if err != nil {
			return err
		}

		if state.ActiveRun != nil {
			existing, restoreErr := restoreCourseRun(*state.ActiveRun, studentID)
			if restoreErr != nil {
				return restoreErr
			}
			result = existing
			if !existing.Status().IsActive() {
				return ErrInvalidCourseRunStartState
			}
			if existing.CourseID() != courseID {
				deferredError = ErrActiveCourse
				return nil
			}
			if existing.Mode() == domain.CourseRunModeCurator {
				coordinatorStaffID, coordinatorErr := useCase.ensureCoordinator(transactionContext, studentID)
				if coordinatorErr != nil {
					if errors.Is(coordinatorErr, ErrNoCurator) {
						deferredError = coordinatorErr
						return nil
					}
					return coordinatorErr
				}
				assignedRun, err := existing.MarkCoordinatorAssigned()
				if err != nil {
					return err
				}
				if err := useCase.courseRuns.AssignCoordinator(
					transactionContext, existing.ID(), coordinatorStaffID,
				); err != nil {
					return err
				}
				result = assignedRun
			}
			return nil
		}

		if state.PausedRun != nil {
			existing, restoreErr := restoreCourseRun(*state.PausedRun, studentID)
			if restoreErr != nil {
				return restoreErr
			}
			result = existing
			if existing.CourseID() != courseID {
				deferredError = ErrActiveCourse
				return nil
			}
			return useCase.resumeRun(transactionContext, studentID, courseID, *state.PausedRun, domain.CourseRunStatusPaused, &result)
		}

		if state.SupersededRun != nil {
			existing, restoreErr := restoreCourseRun(*state.SupersededRun, studentID)
			if restoreErr != nil {
				return restoreErr
			}
			result = existing
			if existing.CourseID() != courseID {
				return ErrInvalidCourseRunStartState
			}
			return useCase.resumeRun(transactionContext, studentID, courseID, *state.SupersededRun, domain.CourseRunStatusSuperseded, &result)
		}

		if state.HasUnmappedLegacyProgress {
			return ErrLegacyProgress
		}

		// Existing runs take precedence over content lookup failures above. Only a
		// genuinely new run requires a valid currently-published snapshot.
		if snapshotReadErr != nil {
			return snapshotReadErr
		}
		if snapshotValidationErr != nil {
			return snapshotValidationErr
		}

		mode := requestedMode
		if state.CourseModePolicy == ports.CourseModePolicyCuratorOnly {
			mode = domain.CourseRunModeCurator
		}

		coordinatorStaffID := int64(0)
		if mode == domain.CourseRunModeCurator {
			coordinatorStaffID, err = useCase.ensureCoordinator(transactionContext, studentID)
			if err != nil {
				return err
			}
		}

		runID, runNumber, err := useCase.courseRuns.NextIdentity(transactionContext, studentID, courseID)
		if err != nil {
			return err
		}

		result, err = domain.NewCourseRun(domain.NewCourseRunParams{
			ID:        runID,
			StudentID: studentID,
			CourseID:  courseID,
			RunNumber: runNumber,
			Mode:      mode,
			Lessons:   snapshotLessons,
		})
		if err != nil {
			return err
		}

		return useCase.courseRuns.Create(transactionContext, result, coordinatorStaffID)
	})
	if err != nil {
		return result, err
	}
	if deferredError != nil {
		return result, deferredError
	}
	return result, nil
}

func (useCase *StartCourseRun) resumeRun(
	ctx context.Context,
	studentID domain.StudentID,
	courseID domain.CourseID,
	persistedState domain.CourseRunState,
	expectedStatus domain.CourseRunStatus,
	result *domain.CourseRun,
) error {
	if persistedState.Status != expectedStatus {
		return ErrInvalidCourseRunStartState
	}

	coordinatorStaffID := int64(0)
	if persistedState.Mode == domain.CourseRunModeCurator {
		var err error
		coordinatorStaffID, err = useCase.ensureCoordinator(ctx, studentID)
		if err != nil {
			return err
		}
	}

	resumedState := persistedState
	resumedState.Status = domain.CourseRunStatusInProgress
	resumed, err := domain.RestoreCourseRun(resumedState)
	if err != nil {
		return err
	}
	if resumed.StudentID() != studentID || resumed.CourseID() != courseID {
		return ErrInvalidCourseRunStartState
	}
	if err := useCase.courseRuns.Resume(ctx, resumed, coordinatorStaffID); err != nil {
		return err
	}
	*result = resumed
	return nil
}

func (useCase *StartCourseRun) ensureCoordinator(
	ctx context.Context,
	studentID domain.StudentID,
) (int64, error) {
	staffID, err := useCase.coordinators.EnsureCourseCoordinator(ctx, studentID)
	if err != nil {
		if errors.Is(err, ports.ErrNoCourseCoordinator) {
			return 0, fmt.Errorf("%w: %w", ErrNoCurator, err)
		}
		return 0, err
	}
	if staffID <= 0 {
		return 0, ErrInvalidCourseRunStartState
	}
	return staffID, nil
}

func restoreCourseRun(
	state domain.CourseRunState,
	expectedStudentID domain.StudentID,
) (domain.CourseRun, error) {
	run, err := domain.RestoreCourseRun(state)
	if err != nil {
		return domain.CourseRun{}, err
	}
	if run.StudentID() != expectedStudentID {
		return domain.CourseRun{}, ErrInvalidCourseRunStartState
	}
	return run, nil
}

func buildCourseRunLessons(
	snapshot ports.PublishedCourseRunSnapshot,
	expectedCourseID domain.CourseID,
) ([]domain.CourseRunLesson, error) {
	if snapshot.CourseID != int64(expectedCourseID) || len(snapshot.Lessons) == 0 {
		return nil, ErrInvalidPublishedCourseSnapshot
	}

	lessons := make([]domain.CourseRunLesson, 0, len(snapshot.Lessons))
	for _, publishedLesson := range snapshot.Lessons {
		if publishedLesson.QuestionCount <= 0 {
			return nil, ErrInvalidPublishedCourseSnapshot
		}

		lessonID, err := domain.NewLessonID(publishedLesson.LessonID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidPublishedCourseSnapshot, err)
		}
		versionID, err := domain.NewLessonVersionID(publishedLesson.LessonVersionID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidPublishedCourseSnapshot, err)
		}
		position, err := domain.NewLessonPosition(publishedLesson.Position)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidPublishedCourseSnapshot, err)
		}
		lesson, err := domain.NewCourseRunLesson(lessonID, versionID, position)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidPublishedCourseSnapshot, err)
		}
		lessons = append(lessons, lesson)
	}
	if _, err := domain.NewCourseRunSnapshot(lessons); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPublishedCourseSnapshot, err)
	}
	return lessons, nil
}
