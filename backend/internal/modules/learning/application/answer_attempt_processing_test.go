package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

type processingStoreFake struct {
	running   int64
	completed domain.EvaluationParams
	failed    domain.AttemptFailureParams
	err       error
}

func (fake *processingStoreFake) MarkAttemptRunning(_ context.Context, id int64) error {
	fake.running = id
	return fake.err
}
func (fake *processingStoreFake) CompleteEvaluation(_ context.Context, params domain.EvaluationParams) error {
	fake.completed = params
	return fake.err
}
func (fake *processingStoreFake) FailAttempt(_ context.Context, params domain.AttemptFailureParams) error {
	fake.failed = params
	return fake.err
}

func TestAnswerAttemptProcessingValidatesAndDelegates(t *testing.T) {
	store := &processingStoreFake{}
	service := NewAnswerAttemptProcessingService(store)
	if err := service.MarkAttemptRunning(context.Background(), 42); err != nil || store.running != 42 {
		t.Fatalf("MarkAttemptRunning: id=%d err=%v", store.running, err)
	}
	err := service.CompleteEvaluation(context.Background(), domain.EvaluationParams{
		AttemptID: 42, Result: "partial", Provider: "provider", Model: "model",
		Duration: 250 * time.Millisecond, MissingPoints: []string{"point"},
	})
	if err != nil || store.completed.AttemptID != 42 || store.completed.Duration != 250*time.Millisecond {
		t.Fatalf("CompleteEvaluation: params=%+v err=%v", store.completed, err)
	}
	err = service.FailAttempt(context.Background(), domain.AttemptFailureParams{
		AttemptID: 43, Provider: "provider", Model: "model", ErrorCode: "timeout", Duration: time.Second,
	})
	if err != nil || store.failed.AttemptID != 43 || store.failed.ErrorCode != "timeout" {
		t.Fatalf("FailAttempt: params=%+v err=%v", store.failed, err)
	}
	if err := service.CompleteEvaluation(context.Background(), domain.EvaluationParams{
		AttemptID: 1, Result: "not-a-result", Provider: "provider", Model: "model",
	}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid result error = %v", err)
	}
	if err := service.MarkAttemptRunning(context.Background(), 0); !errors.Is(err, domain.ErrInvalidIdentifier) {
		t.Fatalf("invalid attempt id error = %v", err)
	}
}
