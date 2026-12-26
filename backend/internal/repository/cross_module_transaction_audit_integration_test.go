package repository

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
)

func TestCrossModuleLearningWritesRejectUnscopedAmbientTransaction(t *testing.T) {
	pool := integrationPool(t)
	runner := platformpostgres.NewTransactionRunner(pool)
	courses := NewCourseEnrollmentRepositoryWithPools(pool, pool)
	enrollments := NewEnrollmentRepositoryWithPools(pool, pool)

	err := runner.Within(context.Background(), func(transactionCtx context.Context) error {
		if _, err := courses.Start(transactionCtx, 73, 91, "ai"); !errors.Is(err, ErrInvalidState) {
			t.Errorf("CourseEnrollmentRepository.Start() error = %v, want ErrInvalidState", err)
		}
		if _, err := enrollments.Complete(transactionCtx, 73, 91); !errors.Is(err, ErrInvalidState) {
			t.Errorf("EnrollmentRepository.Complete() error = %v, want ErrInvalidState", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer Platform transaction failed: %v", err)
	}
}

func TestCreateLessonReferralCodeRejectsUnscopedAmbientTransaction(t *testing.T) {
	pool := integrationPool(t)
	key := make([]byte, 32)
	repository, err := NewStaffManagementRepositoryWithReferralHMACKey(pool, key)
	if err != nil {
		t.Fatalf("create staff repository: %v", err)
	}
	runner := platformpostgres.NewTransactionRunner(pool)
	code := "l_" + strings.Repeat("0", 62)

	err = runner.Within(context.Background(), func(transactionCtx context.Context) error {
		_, createErr := repository.CreateLessonReferralCode(transactionCtx, 1, 1, 1, code)
		if !errors.Is(createErr, ErrInvalidState) {
			t.Fatalf("CreateLessonReferralCode() error = %v, want ErrInvalidState", createErr)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer Platform transaction failed: %v", err)
	}
}

func TestCuratorLearningSystemReadsRejectUnscopedAmbientTransaction(t *testing.T) {
	pool := integrationPool(t)
	repository := NewCuratorLearningRepository(pool)
	runner := platformpostgres.NewTransactionRunner(pool)

	err := runner.Within(context.Background(), func(transactionCtx context.Context) error {
		if _, err := repository.ListCourseLessons(transactionCtx, 1, 2, 3); !errors.Is(err, ErrInvalidState) {
			t.Errorf("ListCourseLessons() error = %v, want ErrInvalidState", err)
		}
		if _, err := repository.ListLessonAnswers(transactionCtx, 1, 2, 3, 4); !errors.Is(err, ErrInvalidState) {
			t.Errorf("ListLessonAnswers() error = %v, want ErrInvalidState", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer Platform transaction failed: %v", err)
	}
}

func TestTelegramOutboxWorkersRejectUnscopedAmbientTransaction(t *testing.T) {
	pool := integrationPool(t)
	conversationDeliveries := NewConversationDeliveryRepository(pool)
	staffNotifications := NewStaffEventNotificationRepository(pool)
	runner := platformpostgres.NewTransactionRunner(pool)

	err := runner.Within(context.Background(), func(transactionCtx context.Context) error {
		if _, err := conversationDeliveries.ClaimDueDelivery(transactionCtx, time.Minute); !errors.Is(err, ErrInvalidState) {
			t.Errorf("ClaimDueDelivery() error = %v, want ErrInvalidState", err)
		}
		if _, err := staffNotifications.ClaimDueStaffEventNotification(transactionCtx, time.Minute); !errors.Is(err, ErrInvalidState) {
			t.Errorf("ClaimDueStaffEventNotification() error = %v, want ErrInvalidState", err)
		}
		if err := conversationDeliveries.MarkDeliverySent(transactionCtx, 1); !errors.Is(err, ErrInvalidState) {
			t.Errorf("MarkDeliverySent() error = %v, want ErrInvalidState", err)
		}
		if err := staffNotifications.MarkStaffEventNotificationSent(transactionCtx, 1); !errors.Is(err, ErrInvalidState) {
			t.Errorf("MarkStaffEventNotificationSent() error = %v, want ErrInvalidState", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer Platform transaction failed: %v", err)
	}
}
