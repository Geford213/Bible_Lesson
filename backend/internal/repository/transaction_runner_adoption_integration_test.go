package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
	"github.com/jackc/pgx/v5/pgconn"
)

// Concurrent transfers must serialize against the existing assignment, not
// merely ensure that two simultaneous first-time assignments cannot coexist.
func TestConcurrentCuratorTransfersFromExistingAssignmentKeepOneActive(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	student := createCuratorTestStudent(t, ctx, pool, "concurrent-curator-transfer-existing")
	adminID := createStaffForCourseTest(t, ctx, pool, "administrator")
	previousCuratorID := createStaffForCourseTest(t, ctx, pool, "curator")
	firstTargetID := createStaffForCourseTest(t, ctx, pool, "curator")
	secondTargetID := createStaffForCourseTest(t, ctx, pool, "curator")

	staff := NewStaffManagementRepository(pool)
	if err := staff.AssignStudentCurator(ctx, adminID, student.ID, previousCuratorID); err != nil {
		t.Fatalf("create initial curator assignment: %v", err)
	}

	const workers = 12
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wait sync.WaitGroup
	for i := 0; i < workers; i++ {
		targetID := firstTargetID
		if i%2 == 1 {
			targetID = secondTargetID
		}
		wait.Add(1)
		go func(curatorID int64) {
			defer wait.Done()
			<-start
			errs <- staff.AssignStudentCurator(ctx, adminID, student.ID, curatorID)
		}(targetID)
	}
	close(start)
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent curator transfer failed: %v", err)
		}
	}
	if t.Failed() {
		return
	}

	var activeCount, endedCount int
	var activeCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'active'),
		       count(*) FILTER (WHERE status = 'ended'),
		       COALESCE(max(curator_staff_id) FILTER (WHERE status = 'active'), 0)
		FROM student_curator_assignments
		WHERE student_id = $1
	`, student.ID).Scan(&activeCount, &endedCount, &activeCuratorID); err != nil {
		t.Fatalf("read assignment history after competing transfers: %v", err)
	}
	if activeCount != 1 || endedCount < 1 ||
		(activeCuratorID != firstTargetID && activeCuratorID != secondTargetID) {
		t.Fatalf("expected one active target assignment and ended previous history: active=%d ended=%d curator=%d",
			activeCount, endedCount, activeCuratorID)
	}

	var conversationCount int
	var conversationCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT count(*), COALESCE(max(assigned_curator_staff_id), 0)
		FROM conversations
		WHERE student_id = $1 AND status = 'active'
	`, student.ID).Scan(&conversationCount, &conversationCuratorID); err != nil {
		t.Fatalf("read active conversation after transfers: %v", err)
	}
	if conversationCount != 1 || conversationCuratorID != activeCuratorID {
		t.Fatalf("conversation and assignment disagree: conversations=%d curator=%d assignment=%d",
			conversationCount, conversationCuratorID, activeCuratorID)
	}

	var activeCuratorParticipants int
	var matchingParticipants int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE participant.left_at IS NULL),
		       count(*) FILTER (WHERE participant.left_at IS NULL AND participant.staff_id = $2)
		FROM conversation_participants participant
		JOIN conversations conversation ON conversation.id = participant.conversation_id
		WHERE conversation.student_id = $1 AND participant.staff_id IS NOT NULL
	`, student.ID, activeCuratorID).Scan(&activeCuratorParticipants, &matchingParticipants); err != nil {
		t.Fatalf("read active curator participants after transfers: %v", err)
	}
	if activeCuratorParticipants != 1 || matchingParticipants != 1 {
		t.Fatalf("expected only the final curator as active conversation participant: active=%d matching=%d",
			activeCuratorParticipants, matchingParticipants)
	}
}

// A repeated completion must observe the committed state and must not enqueue
// another notification for the already completed lesson.
func TestLessonCompletionReplayDoesNotDuplicateNotifications(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	student := createCuratorTestStudent(t, ctx, pool, "lesson-completion-replay")
	adminID := createStaffForCourseTest(t, ctx, pool, "administrator")
	curatorID := createStaffForCourseTest(t, ctx, pool, "curator")
	if err := NewStaffManagementRepository(pool).AssignStudentCurator(ctx, adminID, student.ID, curatorID); err != nil {
		t.Fatalf("assign curator before lesson completion: %v", err)
	}
	courseID, lessonIDs, _ := createCourseForEnrollmentTest(
		t, ctx, pool, fmt.Sprintf("%d", time.Now().UnixNano()), "Completion replay course", 1,
	)
	run, err := NewCourseEnrollmentRepository(pool).Start(ctx, student.ID, courseID, "curator")
	if err != nil {
		t.Fatalf("start course: %v", err)
	}
	lesson := startCuratorTestLesson(t, ctx, pool, student.ID, run, lessonIDs[0], "saved answer")
	enrollments := NewEnrollmentRepository(pool)

	first, err := enrollments.Complete(ctx, student.ID, lesson.enrollment.ID)
	if err != nil {
		t.Fatalf("complete lesson first time: %v", err)
	}
	if first.Status != "completed" || first.CompletedAt == nil {
		t.Fatalf("first completion did not return a committed completed lesson: %+v", first)
	}

	var notificationsAfterFirst int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM staff_event_notification_deliveries
		WHERE event_type = 'student_lesson_completed'
		  AND student_id = $1 AND lesson_enrollment_id = $2
	`, student.ID, lesson.enrollment.ID).Scan(&notificationsAfterFirst); err != nil {
		t.Fatalf("count completion notifications after first call: %v", err)
	}
	if notificationsAfterFirst == 0 {
		t.Fatal("first completion did not create its notification outbox records")
	}

	second, err := enrollments.Complete(ctx, student.ID, lesson.enrollment.ID)
	if err != nil {
		t.Fatalf("repeat completion: %v", err)
	}
	if second.ID != first.ID || second.Status != "completed" ||
		second.CompletedAt == nil || !second.CompletedAt.Equal(*first.CompletedAt) {
		t.Fatalf("repeat completion changed the stored completion: first=%+v second=%+v", first, second)
	}

	var notificationsAfterReplay, lessonRows, completedCourses int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM staff_event_notification_deliveries
		WHERE event_type = 'student_lesson_completed'
		  AND student_id = $1 AND lesson_enrollment_id = $2
	`, student.ID, lesson.enrollment.ID).Scan(&notificationsAfterReplay); err != nil {
		t.Fatalf("count completion notifications after replay: %v", err)
	}
	if notificationsAfterReplay != notificationsAfterFirst {
		t.Fatalf("repeat completion duplicated notifications: before=%d after=%d",
			notificationsAfterFirst, notificationsAfterReplay)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM lesson_enrollments WHERE id = $1 AND status = 'completed'
	`, lesson.enrollment.ID).Scan(&lessonRows); err != nil {
		t.Fatalf("verify completed lesson row: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM course_enrollments WHERE id = $1 AND status = 'completed'
	`, run.Enrollment.ID).Scan(&completedCourses); err != nil {
		t.Fatalf("verify completed course row: %v", err)
	}
	if lessonRows != 1 || completedCourses != 1 {
		t.Fatalf("replayed completion left inconsistent state: completed lessons=%d courses=%d",
			lessonRows, completedCourses)
	}
}

// The assignment write is owned by Mentorship. A failure at that boundary
// must roll back the referral redemption and its later module projections.
func TestReferralAssignmentRollsBackWhenMentorshipWriteFails(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	student := createCuratorTestStudent(t, ctx, pool, "mentorship-write-failure")
	curatorID := createStaffForCourseTest(t, ctx, pool, "curator")
	repository := NewStaffManagementRepository(pool)
	referrals := service.NewStaffReferralService(repository)
	code, err := referrals.GetOrCreateReferralCode(ctx, curatorID)
	if err != nil {
		t.Fatalf("create referral code: %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	functionName := "reject_mentorship_assignment_" + suffix
	triggerName := functionName + "_trigger"
	if _, err := pool.Exec(ctx, fmt.Sprintf(`
		CREATE FUNCTION public.%s() RETURNS trigger
		LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.student_id = %d THEN
				RAISE EXCEPTION 'forced Mentorship assignment failure';
			END IF;
			RETURN NEW;
		END;
		$$
	`, functionName, student.ID)); err != nil {
		t.Fatalf("create Mentorship failure trigger function: %v", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(`
		CREATE TRIGGER %s
		BEFORE INSERT ON public.student_curator_assignments
		FOR EACH ROW EXECUTE FUNCTION public.%s()
	`, triggerName, functionName)); err != nil {
		t.Fatalf("install Mentorship failure trigger: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, fmt.Sprintf(
			"DROP TRIGGER IF EXISTS %s ON public.student_curator_assignments", triggerName,
		)); err != nil {
			t.Errorf("drop Mentorship failure trigger: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, fmt.Sprintf(
			"DROP FUNCTION IF EXISTS public.%s()", functionName,
		)); err != nil {
			t.Errorf("drop Mentorship failure function: %v", err)
		}
	})

	if _, err := referrals.AssignStudentByReferral(ctx, student.ID, code.Code); err == nil {
		t.Fatal("referral redemption succeeded despite the forced Mentorship write failure")
	}

	var assignments, conversations, participants, auditEvents, policies int
	checks := []struct {
		name string
		sql  string
		dest *int
	}{
		{"assignments", "SELECT count(*) FROM student_curator_assignments WHERE student_id = $1", &assignments},
		{"conversations", "SELECT count(*) FROM conversations WHERE student_id = $1", &conversations},
		{"conversation participants", `SELECT count(*) FROM conversation_participants p JOIN conversations c ON c.id = p.conversation_id WHERE c.student_id = $1`, &participants},
		{"referral audit events", "SELECT count(*) FROM audit_events WHERE entity_type = 'student' AND entity_id = $1 AND action = 'student.curator.referral_assign'", &auditEvents},
		{"course mode policies", "SELECT count(*) FROM student_course_mode_policies WHERE student_id = $1", &policies},
	}
	for _, check := range checks {
		if err := pool.QueryRow(ctx, check.sql, student.ID).Scan(check.dest); err != nil {
			t.Fatalf("verify %s after Mentorship rollback: %v", check.name, err)
		}
	}
	if assignments != 0 || conversations != 0 || participants != 0 || auditEvents != 0 || policies != 0 {
		t.Fatalf("Mentorship failure left partial cross-module state: assignments=%d conversations=%d participants=%d audit=%d policies=%d",
			assignments, conversations, participants, auditEvents, policies)
	}
}

// This adapter models a lost COMMIT acknowledgement after the database has
// committed. It is intentionally installed around the real repository runner,
// so this test exercises referral redemption and verifies its durable effects.
type businessCommitOutcomeUnknownRunner struct {
	delegate      platformTransactionRunner
	withinCalls   int
	businessCalls int
}

func (runner *businessCommitOutcomeUnknownRunner) Within(
	ctx context.Context,
	work func(context.Context) error,
) error {
	runner.withinCalls++
	err := runner.delegate.Within(ctx, func(transactionCtx context.Context) error {
		runner.businessCalls++
		return work(transactionCtx)
	})
	if err != nil {
		return err
	}
	return &postgres.CommitOutcomeUnknownError{
		Err: errors.New("simulated lost COMMIT acknowledgement after PostgreSQL commit"),
	}
}

// The caller receives an unknown outcome, not a success or a retry signal. The
// operation is not run again; the committed assignment is verified from SQL.
func TestReferralAssignmentDoesNotRepeatWhenCommitOutcomeIsUnknown(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	student := createCuratorTestStudent(t, ctx, pool, "referral-unknown-commit")
	curatorID := createStaffForCourseTest(t, ctx, pool, "curator")
	repository := NewStaffManagementRepository(pool)
	referrals := service.NewStaffReferralService(repository)
	code, err := referrals.GetOrCreateReferralCode(ctx, curatorID)
	if err != nil {
		t.Fatalf("create referral code: %v", err)
	}

	unknownRunner := &businessCommitOutcomeUnknownRunner{delegate: repository.systemRunner}
	repository.systemRunner = unknownRunner
	if _, err := referrals.AssignStudentByReferral(ctx, student.ID, code.Code); err == nil {
		t.Fatal("expected caller-visible unknown commit outcome")
	} else {
		var unknown *postgres.CommitOutcomeUnknownError
		if !errors.As(err, &unknown) {
			t.Fatalf("commit error = %T (%v), want CommitOutcomeUnknownError", err, err)
		}
	}
	if unknownRunner.withinCalls != 1 || unknownRunner.businessCalls != 1 {
		t.Fatalf("business operation was repeated after unknown commit: runner calls=%d callback calls=%d",
			unknownRunner.withinCalls, unknownRunner.businessCalls)
	}

	var activeAssignments, conversations, activeParticipants, auditEvents int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM student_curator_assignments
		WHERE student_id = $1 AND curator_staff_id = $2 AND status = 'active'
	`, student.ID, curatorID).Scan(&activeAssignments); err != nil {
		t.Fatalf("verify committed referral assignment: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM conversations WHERE student_id = $1 AND status = 'active'
	`, student.ID).Scan(&conversations); err != nil {
		t.Fatalf("verify committed conversation: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM conversation_participants p
		JOIN conversations c ON c.id = p.conversation_id
		WHERE c.student_id = $1 AND p.staff_id = $2 AND p.left_at IS NULL
	`, student.ID, curatorID).Scan(&activeParticipants); err != nil {
		t.Fatalf("verify committed conversation participant: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE entity_type = 'student' AND entity_id = $1
		  AND action = 'student.curator.referral_assign'
	`, student.ID).Scan(&auditEvents); err != nil {
		t.Fatalf("verify committed referral audit event: %v", err)
	}
	if activeAssignments != 1 || conversations != 1 || activeParticipants != 1 || auditEvents != 1 {
		t.Fatalf("unknown commit left missing or duplicated business records: assignments=%d conversations=%d participants=%d audit=%d",
			activeAssignments, conversations, activeParticipants, auditEvents)
	}
}

// Keep the trigger fixture error type visible in this file's imports so a
// PostgreSQL-trigger failure can be asserted without flattening wrapped errors.
var _ = (*pgconn.PgError)(nil)
