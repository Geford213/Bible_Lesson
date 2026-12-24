package api

import (
	"context"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// CompleteAnswerEvaluationCommand is an internal worker command. It is not
// accepted by learner-facing HTTP handlers.
type CompleteAnswerEvaluationCommand struct {
	AttemptID     int64    `json:"attempt_id"`
	Result        string   `json:"result"`
	Explanation   *string  `json:"explanation,omitempty"`
	MissingPoints []string `json:"missing_points"`
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	DurationMS    int64    `json:"duration_ms"`
}

type FailAnswerAttemptCommand struct {
	AttemptID  int64  `json:"attempt_id"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	ErrorCode  string `json:"error_code"`
	DurationMS int64  `json:"duration_ms"`
}

// AnswerAttemptProcessing is an in-process trusted boundary for grading workers.
// It must never be mounted as a student transport endpoint.
type AnswerAttemptProcessing interface {
	MarkAttemptRunning(context.Context, int64) error
	CompleteEvaluation(context.Context, CompleteAnswerEvaluationCommand) error
	FailAttempt(context.Context, FailAnswerAttemptCommand) error
}

type answerAttemptProcessingFacade struct {
	useCases *application.AnswerAttemptProcessingService
}

func NewAnswerAttemptProcessing(useCases *application.AnswerAttemptProcessingService) AnswerAttemptProcessing {
	if useCases == nil {
		return nil
	}
	return &answerAttemptProcessingFacade{useCases: useCases}
}

func (facade *answerAttemptProcessingFacade) MarkAttemptRunning(ctx context.Context, attemptID int64) error {
	if facade == nil || facade.useCases == nil {
		return ErrInvalidState
	}
	if attemptID <= 0 {
		return ErrInvalidInput
	}
	return mapError(facade.useCases.MarkAttemptRunning(ctx, attemptID))
}

func (facade *answerAttemptProcessingFacade) CompleteEvaluation(
	ctx context.Context,
	command CompleteAnswerEvaluationCommand,
) error {
	if facade == nil || facade.useCases == nil {
		return ErrInvalidState
	}
	duration, err := durationFromMilliseconds(command.DurationMS)
	if err != nil {
		return ErrInvalidInput
	}
	if command.AttemptID <= 0 || !validAnswerEvaluationResult(command.Result) ||
		strings.TrimSpace(command.Provider) == "" || strings.TrimSpace(command.Model) == "" {
		return ErrInvalidInput
	}
	return mapError(facade.useCases.CompleteEvaluation(ctx, domain.EvaluationParams{
		AttemptID: command.AttemptID, Result: command.Result,
		Explanation:   cloneAPIString(command.Explanation),
		MissingPoints: append([]string(nil), command.MissingPoints...),
		Provider:      strings.TrimSpace(command.Provider), Model: strings.TrimSpace(command.Model),
		Duration: duration,
	}))
}

func (facade *answerAttemptProcessingFacade) FailAttempt(
	ctx context.Context,
	command FailAnswerAttemptCommand,
) error {
	if facade == nil || facade.useCases == nil {
		return ErrInvalidState
	}
	duration, err := durationFromMilliseconds(command.DurationMS)
	if err != nil {
		return ErrInvalidInput
	}
	if command.AttemptID <= 0 || strings.TrimSpace(command.Provider) == "" ||
		strings.TrimSpace(command.Model) == "" || strings.TrimSpace(command.ErrorCode) == "" {
		return ErrInvalidInput
	}
	return mapError(facade.useCases.FailAttempt(ctx, domain.AttemptFailureParams{
		AttemptID: command.AttemptID,
		Provider:  strings.TrimSpace(command.Provider), Model: strings.TrimSpace(command.Model),
		ErrorCode: strings.TrimSpace(command.ErrorCode), Duration: duration,
	}))
}

func durationFromMilliseconds(value int64) (time.Duration, error) {
	if value < 0 || value > (1<<63-1)/int64(time.Millisecond) {
		return 0, domain.ErrInvalidInput
	}
	return time.Duration(value) * time.Millisecond, nil
}

func validAnswerEvaluationResult(value string) bool {
	switch value {
	case "correct", "partial", "incorrect", "ambiguous", "uncertain":
		return true
	default:
		return false
	}
}

func cloneAPIString(value *string) *string {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

var _ AnswerAttemptProcessing = (*answerAttemptProcessingFacade)(nil)
