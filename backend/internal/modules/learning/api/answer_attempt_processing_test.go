package api

import (
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

func TestDurationFromMillisecondsRejectsNegativeAndOverflow(t *testing.T) {
	if _, err := durationFromMilliseconds(-1); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("negative duration error = %v", err)
	}
	if _, err := durationFromMilliseconds((1<<63-1)/int64(time.Millisecond) + 1); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("overflow duration error = %v", err)
	}
	got, err := durationFromMilliseconds(125)
	if err != nil || got != 125*time.Millisecond {
		t.Fatalf("duration = %v err=%v", got, err)
	}
}

func TestNewAnswerAttemptProcessingRequiresUseCase(t *testing.T) {
	if NewAnswerAttemptProcessing(nil) != nil {
		t.Fatal("facade must not be constructed without use case")
	}
}
