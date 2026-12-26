package repository

import (
	"context"
	"errors"
	"strconv"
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

func TestEnrollmentStartReusesMatchingStudentTransactionAndRollsBackWithOwner(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	student, err := NewStudentRepository(pool).Create(ctx, CreateStudentParams{
		TelegramID: time.Now().UnixNano(), DisplayName: "ambient-enrollment-start",
	})
	if err != nil {
		t.Fatalf("create student: %v", err)
	}
	_, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, pool, strconv.FormatInt(time.Now().UnixNano(), 10), "Ambient enrollment start", 1,
	)
	repository := NewEnrollmentRepositoryWithPools(pool, pool)
	runner := platformpostgres.NewTransactionRunner(pool)
	rollbackErr := errors.New("rollback owner transaction")

	err = runner.Within(withStudentRLS(ctx, student.ID), func(transactionCtx context.Context) error {
		executor, ok := platformpostgres.ExecutorFromContext(transactionCtx)
		if !ok {
			t.Fatal("outer transaction executor is missing")
		}
		studentCtx, err := withStudentTransactionScope(transactionCtx, executor, student.ID)
		if err != nil {
			return err
		}
		enrollment, err := repository.Start(studentCtx, StartEnrollmentParams{
			StudentID: student.ID, LessonID: lessonIDs[0], LessonVersionID: versionIDs[0], Mode: "ai",
		})
		if err != nil {
			return err
		}
		if enrollment.ID <= 0 {
			t.Fatal("EnrollmentRepository.Start() did not return the inserted enrollment")
		}
		return rollbackErr
	})
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("outer transaction error = %v, want rollback sentinel", err)
	}

	var persisted int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM lesson_enrollments
		WHERE student_id = $1 AND lesson_id = $2 AND lesson_version_id = $3
	`, student.ID, lessonIDs[0], versionIDs[0]).Scan(&persisted); err != nil {
		t.Fatalf("check enrollment after owner rollback: %v", err)
	}
	if persisted != 0 {
		t.Fatalf("nested EnrollmentRepository.Start() committed outside its owner transaction: rows=%d", persisted)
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

		if err := conversationDeliveries.MarkDeliveryFailed(transactionCtx, 1, "failed"); !errors.Is(err, ErrInvalidState) {
			t.Errorf("MarkDeliveryFailed() error = %v, want ErrInvalidState", err)
		}
		if err := conversationDeliveries.ScheduleDeliveryRetry(transactionCtx, 1, "retry", time.Second); !errors.Is(err, ErrInvalidState) {
			t.Errorf("ScheduleDeliveryRetry() error = %v, want ErrInvalidState", err)
		}
		if err := conversationDeliveries.DeferDelivery(transactionCtx, 1, time.Now().Add(time.Minute)); !errors.Is(err, ErrInvalidState) {
			t.Errorf("DeferDelivery() error = %v, want ErrInvalidState", err)
		}
		if err := conversationDeliveries.MarkDeliveryCancelled(transactionCtx, 1); !errors.Is(err, ErrInvalidState) {
			t.Errorf("MarkDeliveryCancelled() error = %v, want ErrInvalidState", err)
		}
		if err := staffNotifications.DeferStaffEventNotification(transactionCtx, 1, time.Now().Add(time.Minute)); !errors.Is(err, ErrInvalidState) {
			t.Errorf("DeferStaffEventNotification() error = %v, want ErrInvalidState", err)
		}
		if err := staffNotifications.ScheduleStaffEventNotificationRetry(transactionCtx, 1, "retry", time.Second); !errors.Is(err, ErrInvalidState) {
			t.Errorf("ScheduleStaffEventNotificationRetry() error = %v, want ErrInvalidState", err)
		}
		if err := staffNotifications.MarkStaffEventNotificationFailed(transactionCtx, 1, "failed"); !errors.Is(err, ErrInvalidState) {
			t.Errorf("MarkStaffEventNotificationFailed() error = %v, want ErrInvalidState", err)
		}
		if err := staffNotifications.MarkStaffEventNotificationCancelled(transactionCtx, 1); !errors.Is(err, ErrInvalidState) {
			t.Errorf("MarkStaffEventNotificationCancelled() error = %v, want ErrInvalidState", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer Platform transaction failed: %v", err)
	}
}
