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


func TestBulkApproveLessonRejectsStudentRLSContext(t *testing.T) {
	repo := NewCuratorLearningRepository(nil)
	ctx := withStudentRLS(context.Background(), 73)
	if _, err := repo.ApproveLesson(ctx, 1, 2, 3, 4); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("ApproveLesson() error = %v, want ErrInvalidState", err)
	}
}
