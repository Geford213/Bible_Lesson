package service

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type EnrollmentStore interface {
	Start(context.Context, domain.StartEnrollmentParams) (domain.Enrollment, error)
	GetByIDForStudent(context.Context, int64, int64) (domain.Enrollment, error)
	GetProgress(context.Context, int64, int64) (domain.Progress, error)
	SetCurrentQuestion(context.Context, int64, int64, int64) error
	Complete(context.Context, int64, int64) (domain.Enrollment, error)
}

type AnswerStore interface {
	Submit(context.Context, domain.AnswerSubmission) (domain.SavedAnswer, error)
	GetSavedAnswer(context.Context, int64, int64, int64) (domain.SavedAnswer, error)
	ListAttemptHistory(context.Context, int64, int64, int64) ([]domain.AnswerAttempt, error)
}

type studentCabinetStore interface {
	GetStudentCabinet(context.Context, int64) (domain.StudentCabinet, error)
}

type CourseRunLearningStore interface {
	Start(context.Context, int64, int64, string) (domain.CourseEnrollmentProgress, error)
	GetActiveForStudent(context.Context, int64) (domain.CourseEnrollmentProgress, error)
	GetForStudent(context.Context, int64, int64) (domain.CourseEnrollmentProgress, error)
	GetLessonForRun(context.Context, int64, int64, int64) (domain.Lesson, error)
	ListLessons(context.Context, int64, int64) ([]domain.CourseEnrollmentLesson, error)
}

// LearningContentStore is the compatibility contract consumed by the
// existing Learning service. The Composition Root adapts Content & Catalog's
// public LearningContentReader port to these legacy domain projections.
type LearningContentVersion struct {
	ID       int64
	LessonID int64
	Status   string
}

type LearningContentStore interface {
	GetLessonVersionByID(context.Context, int64, int64) (LearningContentVersion, error)
	ListQuestionsForVersion(context.Context, int64) ([]domain.LessonQuestion, error)
}

type LearningService struct {
	students          StudentStore
	courses           CatalogStore
	questions         QuestionStore
	enrollments       EnrollmentStore
	answers           AnswerStore
	courseEnrollments CourseRunLearningStore
	contentCatalog    LearningContentStore
}

func NewLearningService(
	students StudentStore,
	courses CatalogStore,
	questions QuestionStore,
	enrollments EnrollmentStore,
	answers AnswerStore,
	courseRuns ...CourseRunLearningStore,
) *LearningService {
	service := &LearningService{
		students: students, courses: courses, questions: questions,
		enrollments: enrollments, answers: answers,
	}
	if len(courseRuns) > 0 {
		service.courseEnrollments = courseRuns[0]
	}
	return service
}

// NewLearningServiceWithContentReader keeps Learning's progress/attempt
// persistence in its own stores while obtaining immutable lesson content
// through the Content & Catalog module's public contract.
func NewLearningServiceWithContentReader(
	students StudentStore,
	courses CatalogStore,
	questions QuestionStore,
	enrollments EnrollmentStore,
	answers AnswerStore,
	courseRuns CourseRunLearningStore,
	contentReader LearningContentStore,
) *LearningService {
	service := NewLearningService(students, courses, questions, enrollments, answers, courseRuns)
	service.contentCatalog = contentReader
	return service
}
