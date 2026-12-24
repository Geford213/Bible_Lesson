package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

// CatalogReader is the read port used by the learner-facing catalog
// application service. Implementations return published content only.
type CatalogReader interface {
	ListPublishedCourseCategories(context.Context) ([]domain.CourseCategory, error)
	ListPublishedCourses(context.Context) ([]domain.Course, error)
	GetPublishedCourseByID(context.Context, int64) (domain.Course, error)
	ListPublishedLessonsByCourseID(context.Context, int64) ([]domain.Lesson, error)
	GetPublishedLessonByID(context.Context, int64) (domain.Lesson, error)
	GetPublishedLessonInCourse(context.Context, int64, int64) (domain.Lesson, error)
	ListQuestionsForVersion(context.Context, int64) ([]domain.LessonQuestion, error)
}

// LearningContentReader is the public content contract for Learning and other
// modules. GetLessonVersionByID must return the exact requested immutable
// version, including archived versions; it must never substitute the latest
// published version. Learning owns course-run snapshots and student progress.
//
// GetPublishedCourseRunSnapshot returns the course and all of its published
// lesson versions as one consistent read. The returned lesson projections
// include the question count for the selected immutable version.
type LearningContentReader interface {
	GetPublishedCourseByID(context.Context, int64) (domain.Course, error)
	ListPublishedCourseLessons(context.Context, int64) ([]domain.CourseLesson, error)
	GetPublishedCourseRunSnapshot(context.Context, int64) (domain.Course, []domain.Lesson, error)
	GetLessonVersionByID(context.Context, int64, int64) (domain.LessonVersion, error)
	ListQuestionsForVersion(context.Context, int64) ([]domain.LessonQuestion, error)
}

// StaffCatalogReader provides staff-only projections and may include draft
// and archived content. Authorization remains at the calling boundary.
type StaffCatalogReader interface {
	ListCoursesForStaff(context.Context) ([]domain.Course, error)
	ListLessonsForStaffByCourseID(context.Context, int64) ([]domain.StaffLesson, error)
	ListQuestionsForStaffVersion(context.Context, int64) ([]domain.LessonQuestion, error)
	ListCourseCategoriesForStaff(context.Context) ([]domain.CourseCategory, error)
}
