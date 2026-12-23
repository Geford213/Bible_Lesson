package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

// CategoryWriter persists category authoring operations.
type CategoryWriter interface {
	CreateCourseCategory(context.Context, string, int64) (domain.CourseCategory, error)
}

// CourseWriter persists draft course authoring operations.
type CourseWriter interface {
	CreateDraftCourse(context.Context, domain.CreateCourseParams) (domain.Course, error)
}

// LessonWriter persists lesson authoring operations. ImportDraftLesson must
// persist the lesson and all question materials in one transaction.
type LessonWriter interface {
	CreateDraftLesson(context.Context, domain.CreateLessonParams) (domain.Lesson, error)
	UpdateDraftLessonVersion(context.Context, int64, string, *string, int64) error
	CreateDraftRevision(context.Context, int64, int64) (domain.Lesson, error)
	ImportDraftLesson(context.Context, domain.ImportDraftLessonParams) (domain.Lesson, error)
}

// QuestionWriter persists question content and its associated materials.
type QuestionWriter interface {
	CreateQuestionWithMaterials(context.Context, domain.CreateQuestionParams) (domain.LessonQuestion, error)
	UpdateQuestionWithMaterials(context.Context, int64, domain.CreateQuestionParams, int64) (domain.LessonQuestion, error)
}

// PublicationWriter persists publication state transitions atomically,
// including the existing publication audit and Scripture/Telegraph outbox work.
type PublicationWriter interface {
	PublishLessonVersion(context.Context, int64, int64) error
	PublishCourse(context.Context, int64, int64) error
}

// AuthoringStore is the complete persistence boundary used by the authoring
// application service. Individual use cases should depend on narrower ports.
type AuthoringStore interface {
	StaffCatalogReader
	CategoryWriter
	CourseWriter
	LessonWriter
	QuestionWriter
	PublicationWriter
}
