package repository

import (
	"context"
	"errors"
	"testing"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
)

func TestBulkApproveLessonRejectsStudentTransaction(t *testing.T) {
	repo := NewCuratorLearningRepository(nil)
	ctx := platformpostgres.WithStudentTransaction(
		context.Background(),
		&repositoryExecutorStub{},
		73,
	)
	if _, err := repo.ApproveLesson(ctx, 1, 2, 3, 4); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("ApproveLesson() error = %v, want ErrInvalidState", err)
	}
}

func TestBulkApproveLessonHonorsCancelledContext(t *testing.T) {
	repo := NewCuratorLearningRepository(nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := repo.ApproveLesson(ctx, 1, 2, 3, 4); !errors.Is(err, context.Canceled) {
		t.Fatalf("ApproveLesson() error = %v, want context.Canceled", err)
	}
}
