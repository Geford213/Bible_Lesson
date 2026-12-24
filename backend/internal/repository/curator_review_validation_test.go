package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestNeedsRevisionRequiresNonEmptyCuratorFeedback(t *testing.T) {
	reviews := NewCuratorLearningRepository(nil)
	tests := []struct {
		name     string
		feedback string
	}{
		{name: "empty feedback", feedback: ""},
		{name: "whitespace feedback", feedback: " \t\n "},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := reviews.ReviewAttempt(context.Background(), domain.ReviewAnswerAttemptParams{
				CuratorStaffID: 1,
				AttemptID:      1,
				Decision:       "needs_revision",
				Feedback:       test.feedback,
			})
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("ReviewAttempt() error = %v, want ErrInvalidInput", err)
			}
		})
	}
}
