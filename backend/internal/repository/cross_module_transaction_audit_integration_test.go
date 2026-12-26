package repository

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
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
		if _, err := enrollments.Start(transactionCtx, StartEnrollmentParams{
			StudentID: 73, LessonID: 91, LessonVersionID: 92, Mode: "ai",
		}); !errors.Is(err, ErrInvalidState) {
			t.Errorf("EnrollmentRepository.Start() error = %v, want ErrInvalidState", err)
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

func TestEnrollmentStartReusesMatchingStudentTransaction(t *testing.T) {
	pool := integrationPool(t)
	repository := NewEnrollmentRepositoryWithPools(pool, pool)
	runner := platformpostgres.NewTransactionRunner(pool)
	studentID := int64(9_000_000_000_000_000_000)

	err := runner.Within(context.Background(), func(transactionCtx context.Context) error {
		executor, ok := platformpostgres.ExecutorFromContext(transactionCtx)
		if !ok {
			t.Fatal("outer transaction executor is missing")
		}
		if _, err := executor.Exec(transactionCtx, `
			SELECT set_config('app.rls_student_id', $1, true),
			       set_config('app.rls_telegram_id', '', true)
		`, "9000000000000000000"); err != nil {
			t.Fatalf("set test student RLS context: %v", err)
		}

		studentCtx := platformpostgres.WithStudentTransaction(transactionCtx, executor, studentID)
		_, startErr := repository.Start(studentCtx, StartEnrollmentParams{
			StudentID: studentID, LessonID: 1, LessonVersionID: 1, Mode: "ai",
		})
		if !errors.Is(startErr, ErrNotFound) {
			t.Errorf("EnrollmentRepository.Start() error = %v, want ErrNotFound from the joined transaction", startErr)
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
		if _, err := repository.ReviewAttempt(transactionCtx, domain.ReviewAnswerAttemptParams{
			CuratorStaffID: 1, AttemptID: 2, Decision: "approved",
		}); !errors.Is(err, ErrInvalidState) {
			t.Errorf("ReviewAttempt() error = %v, want ErrInvalidState", err)
		}
		if _, err := repository.ApproveLesson(transactionCtx, 1, 2, 3, 4); !errors.Is(err, ErrInvalidState) {
			t.Errorf("ApproveLesson() error = %v, want ErrInvalidState", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer Platform transaction failed: %v", err)
	}
}

func TestStaffManagementSystemWritesRejectUnscopedAmbientTransaction(t *testing.T) {
	pool := integrationPool(t)
	repository := NewStaffManagementRepository(pool)
	runner := platformpostgres.NewTransactionRunner(pool)

	err := runner.Within(context.Background(), func(transactionCtx context.Context) error {
		if err := repository.AssignStudentCurator(transactionCtx, 1, 2, 3); !errors.Is(err, ErrInvalidState) {
			t.Errorf("AssignStudentCurator() error = %v, want ErrInvalidState", err)
		}
		if err := repository.EndStudentCuratorAssignment(transactionCtx, 1, 2); !errors.Is(err, ErrInvalidState) {
			t.Errorf("EndStudentCuratorAssignment() error = %v, want ErrInvalidState", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer Platform transaction failed: %v", err)
	}
}

func TestConversationSystemExecutorRequiresTrustedSystemTransaction(t *testing.T) {
	pool := integrationPool(t)
	conversations := NewConversationRepositoryWithPools(pool, pool)
	runner := platformpostgres.NewTransactionRunner(pool)

	err := runner.Within(context.Background(), func(transactionCtx context.Context) error {
		_, _, systemErr := conversations.executorForSystem(withSystemAccess(transactionCtx))
		if !errors.Is(systemErr, ErrInvalidState) {
			t.Errorf("executorForSystem() on untrusted ambient Executor error = %v, want ErrInvalidState", systemErr)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer runtime transaction failed: %v", err)
	}

	err = withinSystemPlatformTransaction(context.Background(), runner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		queryCtx, resolved, err := conversations.executorForSystem(transactionCtx)
		if err != nil {
			return err
		}
		contextExecutor, ok := platformpostgres.ExecutorFromContext(queryCtx)
		if !ok || contextExecutor != executor || resolved != executor {
			t.Fatal("ConversationRepository did not reuse the trusted system Executor")
		}

		return withinSystemPlatformTransaction(transactionCtx, runner, func(nestedCtx context.Context, nestedExecutor platformpostgres.Executor) error {
			if nestedExecutor != executor {
				t.Fatal("nested trusted system transaction created a different Executor")
			}
			nestedQueryCtx, actualExecutor, err := conversations.executorForSystem(nestedCtx)
			if err != nil {
				return err
			}
			nestedContextExecutor, ok := platformpostgres.ExecutorFromContext(nestedQueryCtx)
			if !ok || actualExecutor != executor || nestedContextExecutor != executor {
				t.Fatal("nested Conversations operation did not reuse the outer system Executor")
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("trusted system transaction failed: %v", err)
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
