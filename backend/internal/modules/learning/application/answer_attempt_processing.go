package application

import (
	"context"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

// AnswerAttemptProcessingService exposes state transitions only to trusted
// grading workers. It is not part of StudentLearning or any HTTP route.
type AnswerAttemptProcessingService struct {
	store ports.AnswerAttemptProcessingStore
}

func NewAnswerAttemptProcessingService(store ports.AnswerAttemptProcessingStore) *AnswerAttemptProcessingService {
	return &AnswerAttemptProcessingService{store: store}
}

func (service *AnswerAttemptProcessingService) MarkAttemptRunning(ctx context.Context, attemptID int64) error {
	if service == nil || service.store == nil {
		return domain.ErrInvalidState
	}
	if attemptID <= 0 {
		return domain.ErrInvalidIdentifier
	}
	return service.store.MarkAttemptRunning(ctx, attemptID)
}

func (service *AnswerAttemptProcessingService) CompleteEvaluation(
	ctx context.Context,
	params domain.EvaluationParams,
) error {
	if service == nil || service.store == nil {
		return domain.ErrInvalidState
	}
	if params.AttemptID <= 0 {
		return domain.ErrInvalidIdentifier
	}
	if !validAnswerEvaluationResult(params.Result) ||
		strings.TrimSpace(params.Provider) == "" || strings.TrimSpace(params.Model) == "" ||
		params.Duration < 0 {
		return domain.ErrInvalidInput
	}
	return service.store.CompleteEvaluation(ctx, params)
}

func (service *AnswerAttemptProcessingService) FailAttempt(
	ctx context.Context,
	params domain.AttemptFailureParams,
) error {
	if service == nil || service.store == nil {
		return domain.ErrInvalidState
	}
	if params.AttemptID <= 0 {
		return domain.ErrInvalidIdentifier
	}
	if strings.TrimSpace(params.Provider) == "" || strings.TrimSpace(params.Model) == "" ||
		strings.TrimSpace(params.ErrorCode) == "" || params.Duration < 0 {
		return domain.ErrInvalidInput
	}
	return service.store.FailAttempt(ctx, params)
}

func validAnswerEvaluationResult(value string) bool {
	switch value {
	case "correct", "partial", "incorrect", "ambiguous", "uncertain":
		return true
	default:
		return false
	}
}
