package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// SubmitAnswerCommand supplies the exact immutable question/option membership
// resolved through Content Catalog before entering the student transaction.
type SubmitAnswerCommand struct {
	Submission       domain.AnswerSubmission
	LessonVersionID  int64
	AnswerType       string
	QuestionIDs      []int64
	AllowedOptionIDs []int64
}

// StudentLearningStore persists learner-owned progress and answer state.
// All mutating methods require the ambient StudentUnitOfWork transaction.
type StudentLearningStore interface {
	StartLessonEnrollment(context.Context, domain.StartEnrollmentParams) (domain.Enrollment, error)
	GetEnrollmentForStudent(context.Context, domain.StudentID, int64) (domain.Enrollment, error)
	GetCurrentForStudent(context.Context, domain.StudentID) (domain.Enrollment, error)
	GetProgress(context.Context, domain.StudentID, int64) (domain.Progress, error)
	GetNavigationAnswerState(context.Context, domain.StudentID, int64, int64, int64) (*domain.SavedAnswer, *domain.AnswerAttempt, error)
	ListAttemptHistory(context.Context, domain.StudentID, int64, int64, int64) ([]domain.AnswerAttempt, error)
	SubmitAnswer(context.Context, SubmitAnswerCommand) (domain.SavedAnswer, error)
	OpenQuestionPosition(context.Context, domain.StudentID, int64, int64, int64, []int64) (domain.Progress, error)
	NavigateQuestion(context.Context, domain.StudentID, int64, int64, int64, []int64, int) (domain.Progress, bool, error)
}

// LearningQuestionReader obtains immutable, learner-safe lesson questions from
// Content Catalog. Grading keys and answer correctness never cross this port.
type LearningQuestionReader interface {
	GetLearningQuestions(context.Context, int64, int64) ([]domain.LearningQuestion, error)
	GetLessonVersionDescription(context.Context, int64, int64) (*string, error)
}

// AnswerAttemptProcessingStore is a trusted worker-only port. Its adapter must
// be built with bible_system, never the learner runtime pool.
type AnswerAttemptProcessingStore interface {
	MarkAttemptRunning(context.Context, int64) error
	CompleteEvaluation(context.Context, domain.EvaluationParams) error
	FailAttempt(context.Context, domain.AttemptFailureParams) error
}
