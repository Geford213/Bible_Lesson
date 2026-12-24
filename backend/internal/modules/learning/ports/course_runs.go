// Package ports defines the outbound contracts required by Learning use cases.
// Implementations belong in Learning adapters; this package contains no I/O.
package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// StudentUnitOfWork owns the student-scoped transaction boundary. The callback
// receives an opaque transaction context; no database transaction type escapes.
// Implementations must commit only when the callback returns nil and must roll
// back every participant when it returns an error.
type StudentUnitOfWork interface {
	WithinStudent(context.Context, domain.StudentID, func(context.Context) error) error
}

// ActiveStudentReader is a read-only preflight check. Its result is advisory;
// write commands must repeat the check under the student lock in their UoW.
type ActiveStudentReader interface {
	CheckActiveStudent(context.Context, domain.StudentID) error
}

// StudentAccessChecker checks and locks the active student identity in the
// supplied UoW context. The same check must not open or commit another transaction.
type StudentAccessChecker interface {
	EnsureActiveStudent(context.Context, domain.StudentID) error
}

// CourseModePolicyReader reads the policy for the new run inside the current UoW.
// The policy is never applied when an existing run is restored.
type CourseModePolicyReader interface {
	GetCourseModePolicy(context.Context, domain.StudentID) (domain.CourseModePolicy, error)
}

// PublishedCourseSnapshotReader returns one consistent published course
// selection. Every returned lesson contains its exact published lesson-version
// ID and one-based position from the same catalog read snapshot.
type PublishedCourseSnapshotReader interface {
	GetPublishedCourseSnapshot(context.Context, domain.CourseID) ([]domain.CourseRunLesson, error)
}

// CourseCoordinator is the minimal cross-module reference Learning stores on a
// curator-mode course run. Mentorship remains the source of truth for assignment.
type CourseCoordinator struct {
	StaffID int64
}

// CourseCoordinatorAssigner asks Mentorship to ensure an active course
// coordinator inside the caller's UoW. Mentorship owns assignment state and
// coordinates Conversations.ApplyAssignment through its own transaction-aware
// boundary. This port must not begin or commit a transaction.
type CourseCoordinatorAssigner interface {
	EnsureCourseCoordinator(context.Context, domain.StudentID) (CourseCoordinator, error)
}

// UnmappedLegacyProgressReader detects pre-course-run lesson progress that cannot
// be safely attached to a newly-created run. Implementations read only Learning-owned
// persistence and reuse the ambient student transaction when present.
type UnmappedLegacyProgressReader interface {
	HasUnmappedLegacyProgress(context.Context, domain.StudentID) (bool, error)
}

// CourseRunStore reads and writes Learning-owned course-run state. Every write
// method participates in the supplied UoW and must not open a nested transaction.
type CourseRunStore interface {
	// FindCurrentForStudent returns the single current run in in_progress,
	// awaiting_curator or paused state, or domain.ErrNotFound.
	FindCurrentForStudent(context.Context, domain.StudentID) (domain.CourseRunState, error)

	// FindSupersededForCourse returns the newest legacy superseded run and is
	// called only after no current run was found for the student.
	FindSupersededForCourse(context.Context, domain.StudentID, domain.CourseID) (domain.CourseRunState, error)

	// Resume restores a paused/superseded run. It preserves ID, course, run
	// number, mode and snapshot; curatorStaffID is a projection of Mentorship's
	// assignment and may be nil only for AI-mode runs.
	Resume(context.Context, domain.StudentID, domain.CourseRunID, *int64) (domain.CourseRunState, error)

	// UpdateCuratorReference synchronizes the current curator projection on an
	// active curator-mode run and returns the persisted state.
	UpdateCuratorReference(context.Context, domain.StudentID, domain.CourseRunID, int64) (domain.CourseRunState, error)

	// Create writes the course run and all snapshot rows atomically. The caller
	// has already locked/revalidated the student and ensured any required
	// Mentorship/Conversations work in this same UoW. The adapter generates ID/run number.
	Create(context.Context, CreateCourseRun) (domain.CourseRunState, error)

	// GetForStudent and ListLessonStatuses are learner-scoped reads. Missing
	// snapshot lesson statuses are omitted and treated as not completed by Domain.
	GetForStudent(context.Context, domain.StudentID, domain.CourseRunID) (domain.CourseRunState, error)
	ListLessonStatuses(context.Context, domain.StudentID, domain.CourseRunID) (map[domain.LessonID]domain.CourseRunLessonStatus, error)
}

// CreateCourseRun is a validated request to persist a new run. Lessons have
// already been normalized by Domain and must be stored exactly as supplied.
type CreateCourseRun struct {
	StudentID      domain.StudentID
	CourseID       domain.CourseID
	Mode           domain.CourseRunMode
	CuratorStaffID *int64
	Lessons        []domain.CourseRunLesson
}
