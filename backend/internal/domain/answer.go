package domain

import learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"

// SaveTextAnswerParams remains a compatibility command for older callers.
type SaveTextAnswerParams struct {
	StudentID      int64
	EnrollmentID   int64
	QuestionID     int64
	AnswerText     string
	IdempotencyKey string
}

type AnswerSubmission = learningdomain.AnswerSubmission
type SavedAnswer = learningdomain.SavedAnswer
type EvaluationParams = learningdomain.EvaluationParams
type AttemptFailureParams = learningdomain.AttemptFailureParams
type AnswerAttempt = learningdomain.AnswerAttempt
