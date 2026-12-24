package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	learningpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/adapters/postgres"
	learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	learningports "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

func TestLearningPostgresLessonProgressStorePersistsAnswersHistoryAndTrustedGrading(t *testing.T) {
	testPool := integrationPool(t)
	runtimePool := learningRuntimePool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	studentID := createLearningAdapterStudent(t, ctx, testPool, "learning-progress")
	secondStudentID := createLearningAdapterStudent(t, ctx, testPool, "learning-progress-other")
	courseID, lessonIDs, versionIDs := createCourseForEnrollmentTest(
		t, ctx, testPool, fmt.Sprintf("%d", time.Now().UnixNano()),
		"Learning lesson progress adapter", 1, true,
	)
	var questionID, firstOptionID, secondOptionID int64
	if err := testPool.QueryRow(ctx, `
		SELECT q.id, MIN(option.id) FILTER (WHERE option.sort_order = 1),
		       MIN(option.id) FILTER (WHERE option.sort_order = 2)
		FROM lesson_questions q
		JOIN question_options option ON option.question_id = q.id
		WHERE q.lesson_version_id = $1
		GROUP BY q.id
	`, versionIDs[0]).Scan(&questionID, &firstOptionID, &secondOptionID); err != nil {
		t.Fatalf("load test question options: %v", err)
	}
	if questionID <= 0 || firstOptionID <= 0 || secondOptionID <= 0 {
		t.Fatalf("invalid question fixture: question=%d options=%d,%d", questionID, firstOptionID, secondOptionID)
	}

	uow := learningpostgres.NewStudentUnitOfWork(runtimePool)
	runStore := learningpostgres.NewCourseRunStore(runtimePool)
	progressStore := learningpostgres.NewLessonProgressStore(runtimePool)
	run, err := createLearningAdapterRun(
		ctx, uow, runStore, studentID, courseID,
		learningdomain.CourseRunModeAI, learningSnapshotFromFixtures(t, lessonIDs, versionIDs),
	)
	if err != nil {
		t.Fatalf("create course run: %v", err)
	}

	var enrollment learningdomain.Enrollment
	var submitted learningdomain.SavedAnswer
	err = uow.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		var startErr error
		enrollment, startErr = progressStore.StartLessonEnrollment(txCtx, learningdomain.StartEnrollmentParams{
			StudentID: studentID, LessonID: lessonIDs[0], LessonVersionID: versionIDs[0],
			CourseEnrollmentID: int64(run.ID), Mode: "ai",
		})
		if startErr != nil {
			return startErr
		}
		if enrollment.Status != "in_progress" {
			return fmt.Errorf("unexpected enrollment status: %s", enrollment.Status)
		}
		if enrollment.CurrentQuestionID == nil {
			progress, positionErr := progressStore.OpenQuestionPosition(
				txCtx, learningdomain.StudentID(studentID), enrollment.ID, versionIDs[0],
				questionID, []int64{questionID},
			)
			if positionErr != nil {
				return positionErr
			}
			enrollment.CurrentQuestionID = progress.Enrollment.CurrentQuestionID
		}
		command := learningports.SubmitAnswerCommand{
			Submission: learningdomain.AnswerSubmission{
				StudentID: studentID, EnrollmentID: enrollment.ID, QuestionID: questionID,
				SelectedOptionIDs: []int64{firstOptionID},
				IdempotencyKey:    "11111111-1111-4111-8111-111111111111",
			},
			LessonVersionID: versionIDs[0], AnswerType: "single_choice",
			QuestionIDs: []int64{questionID}, AllowedOptionIDs: []int64{firstOptionID, secondOptionID},
		}
		var submitErr error
		submitted, submitErr = progressStore.SubmitAnswer(txCtx, command)
		if submitErr != nil {
			return submitErr
		}
		replayed, replayErr := progressStore.SubmitAnswer(txCtx, command)
		if replayErr != nil {
			return replayErr
		}
		if !replayed.Replayed || replayed.AttemptID != submitted.AttemptID {
			return fmt.Errorf("idempotent submission did not replay the same attempt: first=%+v replay=%+v", submitted, replayed)
		}
		progress, progressErr := progressStore.GetProgress(txCtx, learningdomain.StudentID(studentID), enrollment.ID)
		if progressErr != nil {
			return progressErr
		}
		if progress.AnsweredQuestions != 1 {
			return fmt.Errorf("unexpected persisted progress: %+v", progress)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("start lesson and submit answer: %v", err)
	}

	processing := learningpostgres.NewAnswerAttemptProcessingStore(testPool)
	if err := processing.MarkAttemptRunning(ctx, submitted.AttemptID); err != nil {
		t.Fatalf("mark grading attempt running: %v", err)
	}
	explanation := "Correctly identified the passage."
	if err := processing.CompleteEvaluation(ctx, learningdomain.EvaluationParams{
		AttemptID: submitted.AttemptID, Result: "correct", Explanation: &explanation,
		MissingPoints: []string{}, Provider: "integration-provider", Model: "integration-model",
		Duration: 125 * time.Millisecond,
	}); err != nil {
		t.Fatalf("complete grading attempt: %v", err)
	}

	var failedAttempt learningdomain.SavedAnswer
	err = uow.WithinStudent(ctx, learningdomain.StudentID(studentID), func(txCtx context.Context) error {
		var submitErr error
		failedAttempt, submitErr = progressStore.SubmitAnswer(txCtx, learningports.SubmitAnswerCommand{
			Submission: learningdomain.AnswerSubmission{
				StudentID: studentID, EnrollmentID: enrollment.ID, QuestionID: questionID,
				SelectedOptionIDs: []int64{secondOptionID},
				IdempotencyKey:    "22222222-2222-4222-8222-222222222222",
			},
			LessonVersionID: versionIDs[0], AnswerType: "single_choice",
			QuestionIDs: []int64{questionID}, AllowedOptionIDs: []int64{firstOptionID, secondOptionID},
		})
		return submitErr
	})
	if err != nil {
		t.Fatalf("create second answer attempt: %v", err)
	}
	if err := processing.FailAttempt(ctx, learningdomain.AttemptFailureParams{
		AttemptID: failedAttempt.AttemptID, Provider: "integration-provider",
		Model: "integration-model", ErrorCode: "provider_timeout", Duration: 75 * time.Millisecond,
	}); err != nil {
		t.Fatalf("mark grading attempt failed: %v", err)
	}

	history, err := progressStore.ListAttemptHistory(
		ctx, learningdomain.StudentID(studentID), enrollment.ID, questionID, versionIDs[0],
	)
	if err != nil {
		t.Fatalf("list learner attempt history: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("history must contain both attempts, got %+v", history)
	}
	byID := make(map[int64]learningdomain.AnswerAttempt, len(history))
	for _, attempt := range history {
		byID[attempt.ID] = attempt
	}
	completed := byID[submitted.AttemptID]
	if completed.ProcessingStatus != "completed" || completed.EvaluationResult == nil ||
		*completed.EvaluationResult != "correct" || completed.Explanation == nil ||
		*completed.Explanation != explanation {
		t.Fatalf("attempt history does not reflect trusted evaluation: %+v", completed)
	}
	failed := byID[failedAttempt.AttemptID]
	if failed.ProcessingStatus != "failed" || failed.ErrorCode == nil ||
		*failed.ErrorCode != "provider_timeout" {
		t.Fatalf("attempt history does not reflect trusted failure: %+v", failed)
	}

	err = uow.WithinStudent(ctx, learningdomain.StudentID(secondStudentID), func(txCtx context.Context) error {
		_, readErr := progressStore.GetEnrollmentForStudent(txCtx, learningdomain.StudentID(studentID), enrollment.ID)
		if !errors.Is(readErr, learningpostgres.ErrTransactionScope) {
			return fmt.Errorf("cross-student transaction scope was not rejected: %v", readErr)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("verify student transaction scope: %v", err)
	}

	var attemptCount int
	if err := testPool.QueryRow(ctx, `
		SELECT count(*)::INTEGER
		FROM answer_attempts
		WHERE enrollment_id = $1 AND question_id = $2
	`, enrollment.ID, questionID).Scan(&attemptCount); err != nil {
		t.Fatalf("count persisted answer attempts: %v", err)
	}
	if attemptCount != 2 {
		t.Fatalf("expected one initial and one distinct follow-up attempt; idempotent replay must not add another row: got=%d want=2", attemptCount)
	}
}
