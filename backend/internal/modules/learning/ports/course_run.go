package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// CourseModePolicy is applied only when a genuinely new course run is created.
// Existing runs always retain the mode stored in their original snapshot.
type CourseModePolicy string

const (
	CourseModePolicyChoice      CourseModePolicy = "choice"
	CourseModePolicyCuratorOnly CourseModePolicy = "curator_only"
)

// PublishedCourseRunSnapshot is the Learning-owned projection of the public
// Content & Catalog snapshot contract. It deliberately contains only metadata
// needed to create an immutable course run; grading materials are not included.
type PublishedCourseRunSnapshot struct {
	CourseID int64
	Lessons  []PublishedCourseRunLesson
}

type PublishedCourseRunLesson struct {
	LessonID        int64
	LessonVersionID int64
	Position        int
	QuestionCount   int
}

// PublishedCourseRunSnapshotReader must return the course and its exact
// published lesson versions from one consistent Content & Catalog read.
// Implementations adapt the Content & Catalog public API; they must not query
// Content & Catalog tables directly from Learning.
type PublishedCourseRunSnapshotReader interface {
	GetPublishedCourseRunSnapshot(context.Context, domain.CourseID) (PublishedCourseRunSnapshot, error)
}

// StudentTransactionRunner opens one runtime transaction with the supplied
// student RLS identity. The callback context carries that transaction to every
// participant. Implementations and repositories must reuse it and must not
// begin, commit, or roll back nested transactions inside the callback.
//
// The transaction itself is intentionally opaque: no pgx type crosses a module
// boundary.
type StudentTransactionRunner interface {
	WithinStudent(context.Context, domain.StudentID, func(context.Context) error) error
}

// StudentAccess is a transaction-aware identity check. It must verify that the
// student is active within the transaction supplied by StudentTransactionRunner,
// so an account deactivation cannot race the course-run creation.
type StudentAccess interface {
	RequireActiveStudent(context.Context, domain.StudentID) error
}

// CourseCoordinator is Learning's outbound port to the module that owns curator
// assignments. It must perform any assignment in the current transaction and
// return the assigned staff ID used as a persistence projection by Learning.
type CourseCoordinator interface {
	EnsureCourseCoordinator(context.Context, domain.StudentID) (int64, error)
}

// CourseRunStartState is the locked persistence state needed to decide whether
// a start command returns, resumes, or creates a run. At most one of ActiveRun
// and PausedRun should be selected by the repository. SupersededRun is selected
// only for the requested course and is considered after active/paused runs.
type CourseRunStartState struct {
	ActiveRun                 *domain.CourseRunState
	PausedRun                 *domain.CourseRunState
	SupersededRun             *domain.CourseRunState
	CourseModePolicy          CourseModePolicy
	HasUnmappedLegacyProgress bool
}

// CourseRunRepository owns Learning persistence. LoadStartState must lock the
// student row and the relevant course-run rows in the current transaction.
// NextIdentity reserves an ID and run number in that same transaction context.
// Create writes the run and its immutable lesson snapshot atomically. Resume
// changes only the status/coordinator projection and retains the original mode,
// run number, and lesson/version snapshot.
type CourseRunRepository interface {
	LoadStartState(context.Context, domain.StudentID, domain.CourseID) (CourseRunStartState, error)
	NextIdentity(context.Context, domain.StudentID, domain.CourseID) (domain.CourseRunID, domain.RunNumber, error)
	Create(context.Context, domain.CourseRun, int64) error
	Resume(context.Context, domain.CourseRun, int64) error
	UpdateCoordinatorProjection(context.Context, domain.CourseRunID, int64) error
}
