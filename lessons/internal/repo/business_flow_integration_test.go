package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/lessons/internal/clients"
	"github.com/Quantum103/Tele_arch/lessons/internal/database"
	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

type businessFlowUserStub struct {
	studentID int64
	curatorID int64
}

func (s *businessFlowUserStub) GetLearningContext(context.Context, int64) (clients.StudentLearningContext, error) {
	curatorID := s.curatorID
	return clients.StudentLearningContext{
		StudentID: s.studentID, AccountStatus: "active",
		CourseModePolicy: "choice", ActiveCuratorStaffID: &curatorID,
	}, nil
}

func (s *businessFlowUserStub) EnsureCuratorAssignment(context.Context, int64) (int64, error) {
	return s.curatorID, nil
}

func (s *businessFlowUserStub) ListAssignedStudents(context.Context, int64) ([]clients.AssignedStudent, error) {
	return []clients.AssignedStudent{{ID: s.studentID, DisplayName: "Business flow integration student"}}, nil
}

func (s *businessFlowUserStub) AuthorizeCourseAccess(context.Context, int64, int64, int64) error {
	return nil
}

func (s *businessFlowUserStub) AuthorizeAttemptReview(context.Context, int64, int64, int64) error {
	return nil
}

func (s *businessFlowUserStub) CreateCuratorReviewFeedback(context.Context, int64, int64, int64, string) error {
	return nil
}

type businessFlowCompletionNotifier struct{}

func (businessFlowCompletionNotifier) NotifyLessonCompleted(context.Context, int64, int64) error {
	return nil
}

// TestBusinessFlowPostgreSQL exercises the real Lessons schema, runtime role,
// signed RLS context, repository transactions and the student/curator lifecycle.
// The container-validation workflow supplies a freshly migrated disposable DB.
func TestBusinessFlowPostgreSQL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("LESSONS_TEST_DATABASE_URL"))
	keyPath := strings.TrimSpace(os.Getenv("LESSONS_TEST_RLS_CONTEXT_KEY_FILE"))
	keyIDPath := strings.TrimSpace(os.Getenv("LESSONS_TEST_RLS_CONTEXT_KEY_ID_FILE"))
	if dsn == "" || keyPath == "" || keyIDPath == "" {
		t.Skip("LESSONS_TEST_DATABASE_URL and signed RLS key files are required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	key, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read Lessons signed RLS key: %v", err)
	}
	keyIDBytes, err := os.ReadFile(keyIDPath)
	if err != nil {
		t.Fatalf("read Lessons signed RLS key ID: %v", err)
	}
	keyID := strings.TrimSpace(string(keyIDBytes))
	pool, err := database.OpenPool(ctx, dsn, 8, "lessons_runtime", false)
	if err != nil {
		t.Fatalf("open Lessons runtime PostgreSQL pool: %v", err)
	}
	defer pool.Close()

	executor, err := NewSignedDatabaseExecutor(pool, key, keyID)
	if err != nil {
		t.Fatalf("create signed Lessons database executor: %v", err)
	}

	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatalf("generate business-flow fixture identity: %v", err)
	}
	suffix := hex.EncodeToString(nonce[:])
	studentID := int64(8_000_000_000) + int64(nonce[0])*1_000_000 + int64(nonce[1])*1_000 + int64(nonce[2])
	curatorID := int64(9_000_000_000) + int64(nonce[3])*1_000_000 + int64(nonce[4])*1_000 + int64(nonce[5])

	catalog := NewCatalogRepositoryWithExecutor(executor)
	course, err := catalog.CreateDraftCourse(ctx, domain.CreateCourseParams{
		Slug: "business-flow-" + suffix, Title: "Business flow " + suffix,
		CreatedByStaffID: curatorID,
	})
	if err != nil {
		t.Fatalf("create draft course: %v", err)
	}

	lesson, err := catalog.ImportDraftLesson(ctx, domain.ImportDraftLessonParams{
		CourseID: course.ID, Title: "Imported business-flow lesson " + suffix,
		CreatedByStaffID: curatorID,
		Questions: []domain.ImportDraftQuestionParams{{
			Number: 1, Prompt: "What is the integration test checking?",
			AnswerType: "text", ExpectedAnswer: "the complete business flow",
		}},
	})
	if err != nil {
		t.Fatalf("atomically import lesson and question: %v", err)
	}
	if lesson.LessonVersionID <= 0 {
		t.Fatalf("import did not return a lesson version: %+v", lesson)
	}
	if err := catalog.PublishCourse(ctx, course.ID, curatorID); err != nil {
		t.Fatalf("publish course and lesson version: %v", err)
	}

	user := &businessFlowUserStub{studentID: studentID, curatorID: curatorID}
	courseRuns := NewCourseEnrollmentRepositoryWithExecutor(executor, user)
	run, err := courseRuns.Start(ctx, studentID, course.ID, "curator")
	if err != nil {
		t.Fatalf("start curator-mode course: %v", err)
	}
	if run.Enrollment.ID <= 0 || run.TotalLessons != 1 {
		t.Fatalf("unexpected course run snapshot: %+v", run)
	}
	runLessons, err := courseRuns.ListLessons(ctx, studentID, run.Enrollment.ID)
	if err != nil {
		t.Fatalf("list lessons in course run: %v", err)
	}
	if len(runLessons) != 1 || runLessons[0].LessonID != lesson.ID ||
		runLessons[0].LessonVersionID != lesson.LessonVersionID {
		t.Fatalf("course run did not snapshot the imported lesson version: %+v", runLessons)
	}

	enrollments := NewEnrollmentRepositoryWithExecutor(executor)
	enrollments.SetCompletionNotifier(businessFlowCompletionNotifier{})
	enrollment, err := enrollments.Start(ctx, domain.StartEnrollmentParams{
		StudentID: studentID, LessonID: lesson.ID,
		LessonVersionID: lesson.LessonVersionID,
		CourseEnrollmentID: run.Enrollment.ID, Mode: "curator",
	})
	if err != nil {
		t.Fatalf("start lesson in course run: %v", err)
	}

	var questionID int64
	if err := executor.QueryRow(ctx,
		"SELECT id FROM lesson_questions WHERE lesson_version_id = $1 ORDER BY question_number LIMIT 1",
		lesson.LessonVersionID,
	).Scan(&questionID); err != nil {
		t.Fatalf("load imported question: %v", err)
	}
	answers := NewAnswerRepositoryWithExecutor(executor)
	const idempotencyKey = "f1b3dcb7-6d3c-4f4a-9b2d-3d4c5e6f7081"
	submission := domain.AnswerSubmission{
		StudentID: studentID, EnrollmentID: enrollment.ID, QuestionID: questionID,
		AnswerText: "The complete business flow", IdempotencyKey: idempotencyKey,
	}
	saved, err := answers.Submit(ctx, submission)
	if err != nil {
		t.Fatalf("submit answer: %v", err)
	}
	if saved.AttemptID <= 0 || saved.ProcessingStatus != "pending" {
		t.Fatalf("unexpected saved answer: %+v", saved)
	}
	replayed, err := answers.Submit(ctx, submission)
	if err != nil {
		t.Fatalf("replay answer submission: %v", err)
	}
	if !replayed.Replayed || replayed.AttemptID != saved.AttemptID {
		t.Fatalf("answer replay created a new attempt: first=%+v replay=%+v", saved, replayed)
	}
	stored, err := answers.GetSavedAnswer(ctx, studentID, enrollment.ID, questionID)
	if err != nil {
		t.Fatalf("read persisted student answer: %v", err)
	}
	if stored.AnswerText != submission.AnswerText || stored.AttemptID != saved.AttemptID {
		t.Fatalf("persisted answer differs from submission: %+v", stored)
	}

	completed, err := enrollments.Complete(ctx, studentID, enrollment.ID)
	if err != nil {
		t.Fatalf("complete lesson: %v", err)
	}
	if completed.Status != "completed" {
		t.Fatalf("lesson status = %q, want completed", completed.Status)
	}

	curators := NewCuratorLearningRepositoryWithExecutor(executor, user)
	review, err := curators.ReviewAttempt(ctx, domain.ReviewAnswerAttemptParams{
		CuratorStaffID: curatorID, AttemptID: saved.AttemptID, Decision: "approved",
	})
	if err != nil {
		t.Fatalf("curator approves submitted answer: %v", err)
	}
	if review.Decision != "approved" || review.AnswerAttemptID != saved.AttemptID {
		t.Fatalf("unexpected curator review: %+v", review)
	}
	reviewReplay, err := curators.ReviewAttempt(ctx, domain.ReviewAnswerAttemptParams{
		CuratorStaffID: curatorID, AttemptID: saved.AttemptID, Decision: "approved",
	})
	if err != nil {
		t.Fatalf("replay curator review: %v", err)
	}
	if !reviewReplay.Replayed || reviewReplay.ID != review.ID {
		t.Fatalf("curator review replay was not idempotent: first=%+v replay=%+v", review, reviewReplay)
	}

	statistics := domain.DashboardStatistics{}
	if err := NewDashboardStatisticsRepositoryWithExecutor(executor).AddLearningAnalytics(
		ctx, []int64{studentID}, "UTC", &statistics,
	); err != nil {
		t.Fatalf("calculate learning dashboard statistics: %v", err)
	}
	if statistics.Learning.CompletedLessonParticipants != 1 ||
		statistics.Learning.CompletedCourseParticipants != 1 {
		t.Fatalf("dashboard did not reflect completed learning flow: %+v", statistics.Learning)
	}
	if statistics.CourseProgress.Courses != 1 ||
		statistics.CourseProgress.TotalLessons != 1 ||
		statistics.CourseProgress.CompletedLessons != 1 {
		t.Fatalf("dashboard course progress is inconsistent: %+v", statistics.CourseProgress)
	}

	t.Logf("verified course=%d lesson=%d run=%d enrollment=%d attempt=%d review=%d",
		course.ID, lesson.ID, run.Enrollment.ID, enrollment.ID, saved.AttemptID, review.ID)
	_ = fmt.Sprintf("business-flow-%s", suffix)
}
