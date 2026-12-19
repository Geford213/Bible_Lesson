package repository

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestDashboardAnalyticsReturnRegistrationSeriesDistributionsAndScopedCourseProgress(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	location, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatalf("load test timezone: %v", err)
	}
	now := time.Date(2026, time.December, 19, 15, 0, 0, 0, location)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	createStaff := func(name, email string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, "INSERT INTO staff_accounts (display_name, email, account_status) VALUES ($1, $2, 'active') RETURNING id", name, email).Scan(&id); err != nil {
			t.Fatalf("create test staff %s: %v", email, err)
		}
		return id
	}
	adminID := createStaff("dashboard-analytics-admin", "dashboard-analytics-admin-"+suffix+"@example.test")
	curatorID := createStaff("dashboard-analytics-curator", "dashboard-analytics-curator-"+suffix+"@example.test")
	otherCuratorID := createStaff("dashboard-analytics-other-curator", "dashboard-analytics-other-"+suffix+"@example.test")

	var adminRoleID, curatorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		t.Fatalf("load administrator role: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'curator'").Scan(&curatorRoleID); err != nil {
		t.Fatalf("load curator role: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id) VALUES ($1, $2, NULL), ($3, $4, $1), ($5, $4, $1)", adminID, adminRoleID, curatorID, curatorRoleID, otherCuratorID); err != nil {
		t.Fatalf("assign dashboard analytics staff roles: %v", err)
	}

	telegramBase := time.Now().UnixNano()
	type testStudent struct{ id int64 }
	createStudent := func(offset int64, name, status string, registeredAt time.Time) testStudent {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, "INSERT INTO students (telegram_id, display_name, account_status, registered_at) VALUES ($1, $2, $3, $4) RETURNING id", telegramBase+offset, name, status, registeredAt).Scan(&id); err != nil {
			t.Fatalf("create dashboard test student %s: %v", name, err)
		}
		return testStudent{id: id}
	}
	studentToday := createStudent(1, "analytics-today", "active", time.Date(2026, 12, 19, 10, 0, 0, 0, location))
	studentWeek := createStudent(2, "analytics-week", "inactive", time.Date(2026, 12, 16, 10, 0, 0, 0, location))
	studentMonth := createStudent(3, "analytics-month", "active", time.Date(2026, 12, 5, 10, 0, 0, 0, location))
	studentYear := createStudent(4, "analytics-year", "blocked", time.Date(2026, 10, 10, 10, 0, 0, 0, location))
	studentIDs := []int64{studentToday.id, studentWeek.id, studentMonth.id, studentYear.id}
	staffIDs := []int64{adminID, curatorID, otherCuratorID}
	courseIDs := make([]int64, 0, 2)
	lessonIDs := make([]int64, 0, 3)
	versionIDs := make([]int64, 0, 3)
	runIDs := make([]int64, 0, 4)
	questionIDs := make([]int64, 0, 2)
	answerIDs := make([]int64, 0, 2)
	attemptIDs := make([]int64, 0, 2)

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cleanupCancel()
		cleanup := []struct {
			label string
			query string
			args  []any
		}{
			{"answer attempt reviews", "DELETE FROM answer_attempt_reviews WHERE answer_attempt_id = ANY($1::bigint[])", []any{attemptIDs}},
			{"answer attempts", "DELETE FROM answer_attempts WHERE id = ANY($1::bigint[])", []any{attemptIDs}},
			{"student answers", "DELETE FROM student_answers WHERE id = ANY($1::bigint[])", []any{answerIDs}},
			{"lesson questions", "DELETE FROM lesson_questions WHERE id = ANY($1::bigint[])", []any{questionIDs}},
			{"lesson enrollments", "DELETE FROM lesson_enrollments WHERE course_enrollment_id = ANY($1::bigint[])", []any{runIDs}},
			{"course lesson snapshots", "DELETE FROM course_enrollment_lessons WHERE course_enrollment_id = ANY($1::bigint[])", []any{runIDs}},
			{"course enrollments", "DELETE FROM course_enrollments WHERE student_id = ANY($1::bigint[])", []any{studentIDs}},
			{"student curator assignments", "DELETE FROM student_curator_assignments WHERE student_id = ANY($1::bigint[])", []any{studentIDs}},
			{"students", "DELETE FROM students WHERE id = ANY($1::bigint[])", []any{studentIDs}},
			{"course lessons", "DELETE FROM course_lessons WHERE course_id = ANY($1::bigint[])", []any{courseIDs}},
			{"lesson versions", "DELETE FROM lesson_versions WHERE id = ANY($1::bigint[])", []any{versionIDs}},
			{"lessons", "DELETE FROM lessons WHERE id = ANY($1::bigint[])", []any{lessonIDs}},
			{"courses", "DELETE FROM courses WHERE id = ANY($1::bigint[])", []any{courseIDs}},
			{"staff roles", "DELETE FROM staff_role_assignments WHERE staff_id = ANY($1::bigint[])", []any{staffIDs}},
			{"staff accounts", "DELETE FROM staff_accounts WHERE id = ANY($1::bigint[])", []any{staffIDs}},
		}
		for _, item := range cleanup {
			if _, err := pool.Exec(cleanupCtx, item.query, item.args...); err != nil {
				t.Errorf("cleanup dashboard %s: %v", item.label, err)
			}
		}
	})

	if _, err := pool.Exec(ctx, "INSERT INTO student_curator_assignments (student_id, curator_staff_id, assigned_by_staff_id) VALUES ($1, $3, $4), ($2, $3, $4), ($5, $6, $4)", studentToday.id, studentWeek.id, curatorID, adminID, studentMonth.id, otherCuratorID); err != nil {
		t.Fatalf("create dashboard curator assignments: %v", err)
	}

	createCourse := func(slug, title string, lessonCount int) (int64, []int64, []int64) {
		t.Helper()
		var courseID int64
		if err := pool.QueryRow(ctx, "INSERT INTO courses (slug, title, status, created_by_staff_id, published_at) VALUES ($1, $2, 'draft', NULL, NULL) RETURNING id", slug+"-"+suffix, title).Scan(&courseID); err != nil {
			t.Fatalf("create course %s: %v", title, err)
		}
		courseIDs = append(courseIDs, courseID)
		lessonIDs := make([]int64, 0, lessonCount)
		versionIDs := make([]int64, 0, lessonCount)
		for index := 1; index <= lessonCount; index++ {
			var lessonID, versionID int64
			if err := pool.QueryRow(ctx, "INSERT INTO lessons DEFAULT VALUES RETURNING id").Scan(&lessonID); err != nil {
				t.Fatalf("create lesson for %s: %v", title, err)
			}
			lessonIDs = append(lessonIDs, lessonID)
			if err := pool.QueryRow(ctx, "INSERT INTO lesson_versions (lesson_id, version_number, title, status, created_by_staff_id, published_at) VALUES ($1, 1, $2, 'draft', NULL, NULL) RETURNING id", lessonID, fmt.Sprintf("%s — урок %d", title, index)).Scan(&versionID); err != nil {
				t.Fatalf("create draft lesson version for %s: %v", title, err)
			}
			versionIDs = append(versionIDs, versionID)
			if _, err := pool.Exec(ctx, "INSERT INTO course_lessons (course_id, lesson_id, position) VALUES ($1, $2, $3)", courseID, lessonID, index); err != nil {
				t.Fatalf("add lesson to course %s: %v", title, err)
			}
		}
		return courseID, lessonIDs, versionIDs
	}
	courseOneID, courseOneLessons, courseOneVersions := createCourse("dashboard-analytics-one", "Курс аналитики 1", 2)
	courseTwoID, courseTwoLessons, courseTwoVersions := createCourse("dashboard-analytics-two", "Курс аналитики 2", 1)

	type testRun struct{ id int64 }
	createRun := func(studentID, courseID int64, mode, status string, assignedCuratorID *int64) testRun {
		t.Helper()
		var id int64
		var startedAt, completedAt any
		if status == "completed" {
			startedAt, completedAt = now.Add(-48*time.Hour), now.Add(-24*time.Hour)
		} else {
			startedAt = now.Add(-24 * time.Hour)
		}
		if err := pool.QueryRow(ctx, "INSERT INTO course_enrollments (student_id, course_id, run_number, mode, curator_staff_id, status, started_at, completed_at, created_at, updated_at) VALUES ($1, $2, 1, $3, $4, $5, $6, $7, $6, $6) RETURNING id", studentID, courseID, mode, assignedCuratorID, status, startedAt, completedAt).Scan(&id); err != nil {
			t.Fatalf("create course run for student %d: %v", studentID, err)
		}
		runIDs = append(runIDs, id)
		return testRun{id: id}
	}
	addRunLessons := func(runID, studentID int64, mode string, lessonIDs, versionIDs []int64, statuses []string) {
		t.Helper()
		for index, lessonID := range lessonIDs {
			if _, err := pool.Exec(ctx, "INSERT INTO course_enrollment_lessons (course_enrollment_id, lesson_id, lesson_version_id, position) VALUES ($1, $2, $3, $4)", runID, lessonID, versionIDs[index], index+1); err != nil {
				t.Fatalf("add frozen lesson %d to course run %d: %v", lessonID, runID, err)
			}
			status := statuses[index]
			var startedAt, completedAt any
			if status == "completed" {
				startedAt, completedAt = now.Add(-48*time.Hour), now.Add(-24*time.Hour)
			} else if status == "in_progress" {
				startedAt = now.Add(-12 * time.Hour)
			}
			if _, err := pool.Exec(ctx, "INSERT INTO lesson_enrollments (student_id, lesson_id, lesson_version_id, mode, course_enrollment_id, status, started_at, completed_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)", studentID, lessonID, versionIDs[index], mode, runID, status, startedAt, completedAt); err != nil {
				t.Fatalf("create lesson progress for student %d: %v", studentID, err)
			}
		}
	}

	runToday := createRun(studentToday.id, courseOneID, "ai", "in_progress", nil)
	addRunLessons(runToday.id, studentToday.id, "ai", courseOneLessons, courseOneVersions, []string{"completed", "in_progress"})
	runWeek := createRun(studentWeek.id, courseOneID, "curator", "in_progress", &curatorID)
	addRunLessons(runWeek.id, studentWeek.id, "curator", courseOneLessons, courseOneVersions, []string{"not_started", "in_progress"})
	runMonth := createRun(studentMonth.id, courseTwoID, "curator", "in_progress", &otherCuratorID)
	addRunLessons(runMonth.id, studentMonth.id, "curator", courseTwoLessons, courseTwoVersions, []string{"in_progress"})
	runYear := createRun(studentYear.id, courseTwoID, "ai", "completed", nil)
	addRunLessons(runYear.id, studentYear.id, "ai", courseTwoLessons, courseTwoVersions, []string{"completed"})

	createReviewedAnswer := func(runID, lessonID, versionID int64, reviewerID int64, decision string, createdAt, reviewedAt time.Time) {
		t.Helper()
		var lessonEnrollmentID int64
		if err := pool.QueryRow(ctx, "SELECT id FROM lesson_enrollments WHERE course_enrollment_id = $1 AND lesson_id = $2", runID, lessonID).Scan(&lessonEnrollmentID); err != nil {
			t.Fatalf("load lesson enrollment for curator review: %v", err)
		}
		var questionID int64
		var questionNumber int
		if err := pool.QueryRow(ctx, "SELECT COALESCE(max(question_number), 0) + 1 FROM lesson_questions WHERE lesson_version_id = $1", versionID).Scan(&questionNumber); err != nil {
			t.Fatalf("get next lesson question number for curator review: %v", err)
		}
		if err := pool.QueryRow(ctx, "INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer) VALUES ($1, $2, 'Тестовый вопрос', 'Тестовый ответ') RETURNING id", versionID, questionNumber).Scan(&questionID); err != nil {
			t.Fatalf("create lesson question for curator review: %v", err)
		}
		questionIDs = append(questionIDs, questionID)
		var answerID int64
		if err := pool.QueryRow(ctx, "INSERT INTO student_answers (enrollment_id, lesson_version_id, question_id, answer_text) VALUES ($1, $2, $3, 'Ответ участника') RETURNING id", lessonEnrollmentID, versionID, questionID).Scan(&answerID); err != nil {
			t.Fatalf("create student answer for curator review: %v", err)
		}
		answerIDs = append(answerIDs, answerID)
		var attemptID int64
		if err := pool.QueryRow(ctx, "INSERT INTO answer_attempts (answer_id, enrollment_id, lesson_version_id, question_id, submitted_answer_text, processing_status, evaluation_result, created_at, completed_at) VALUES ($1, $2, $3, $4, 'Ответ участника', 'completed', 'correct', $5, $6) RETURNING id", answerID, lessonEnrollmentID, versionID, questionID, createdAt, createdAt.Add(30*time.Minute)).Scan(&attemptID); err != nil {
			t.Fatalf("create answer attempt for curator review: %v", err)
		}
		attemptIDs = append(attemptIDs, attemptID)
		if _, err := pool.Exec(ctx, "INSERT INTO answer_attempt_reviews (answer_attempt_id, curator_staff_id, decision, reviewed_at) VALUES ($1, $2, $3, $4)", attemptID, reviewerID, decision, reviewedAt); err != nil {
			t.Fatalf("create curator review: %v", err)
		}
	}
	createReviewedAnswer(runToday.id, courseOneLessons[0], courseOneVersions[0], curatorID, "approved", now.Add(-5*time.Hour), now.Add(-3*time.Hour))
	createReviewedAnswer(runToday.id, courseOneLessons[1], courseOneVersions[1], curatorID, "needs_revision",
		now.Add(-15*24*time.Hour-5*time.Hour), now.Add(-15*24*time.Hour-3*time.Hour))
	createReviewedAnswer(runToday.id, courseOneLessons[1], courseOneVersions[1], curatorID, "approved",
		now.Add(-45*24*time.Hour-5*time.Hour), now.Add(-45*24*time.Hour-3*time.Hour))
	createReviewedAnswer(runMonth.id, courseTwoLessons[0], courseTwoVersions[0], otherCuratorID, "needs_revision", now.Add(-8*time.Hour), now.Add(-4*time.Hour))

	repository := NewStaffManagementRepository(pool)
	adminStatistics, err := repository.GetDashboardStatistics(ctx, adminID, now, "Europe/Amsterdam")
	if err != nil {
		t.Fatalf("get administrator dashboard analytics: %v", err)
	}
	if adminStatistics.Scope != "global" || adminStatistics.Participants.Total != 4 {
		t.Fatalf("unexpected global scope/participant count: %+v", adminStatistics)
	}
	if adminStatistics.CuratorPerformancePeriodDays != 30 {
		t.Fatalf("default administrator curator period = %d, want 30", adminStatistics.CuratorPerformancePeriodDays)
	}
	if len(adminStatistics.LessonCompletionSeries) != 14 ||
		adminStatistics.LessonCompletionSeries[12].Key != "2026-12-18" ||
		adminStatistics.LessonCompletionSeries[12].Count != 2 {
		t.Fatalf("unexpected daily lesson completion series: %+v", adminStatistics.LessonCompletionSeries)
	}
	var primaryCuratorFound, secondaryCuratorFound bool
	for _, item := range adminStatistics.CuratorPerformance {
		switch item.CuratorStaffID {
		case curatorID:
			primaryCuratorFound = true
			if item.ActiveStudents != 1 || item.ReviewsCount != 2 ||
				item.ApprovedReviews != 1 || item.RevisionRequests != 1 ||
				item.MedianReviewHours == nil || *item.MedianReviewHours != 2 {
				t.Fatalf("unexpected primary curator performance: %+v", item)
			}
		case otherCuratorID:
			secondaryCuratorFound = true
			if item.ActiveStudents != 1 || item.ReviewsCount != 1 ||
				item.ApprovedReviews != 0 || item.RevisionRequests != 1 ||
				item.MedianReviewHours == nil || *item.MedianReviewHours != 4 {
				t.Fatalf("unexpected secondary curator performance: %+v", item)
			}
		}
	}
	if !primaryCuratorFound || !secondaryCuratorFound {
		t.Fatalf("dashboard performance omitted test curators: %+v", adminStatistics.CuratorPerformance)
	}

	weekStatistics, err := repository.GetDashboardStatisticsForPeriod(ctx, adminID, now, "Europe/Amsterdam", 7)
	if err != nil {
		t.Fatalf("get 7-day curator dashboard analytics: %v", err)
	}
	if weekStatistics.CuratorPerformancePeriodDays != 7 {
		t.Fatalf("7-day dashboard period = %d, want 7", weekStatistics.CuratorPerformancePeriodDays)
	}
	for _, item := range weekStatistics.CuratorPerformance {
		if item.CuratorStaffID == curatorID {
			if item.ReviewsCount != 1 || item.ApprovedReviews != 1 || item.RevisionRequests != 0 ||
				item.MedianReviewHours == nil || *item.MedianReviewHours != 2 {
				t.Fatalf("7-day curator metrics included older reviews: %+v", item)
			}
		}
	}
	quarterStatistics, err := repository.GetDashboardStatisticsForPeriod(ctx, adminID, now, "Europe/Amsterdam", 90)
	if err != nil {
		t.Fatalf("get 90-day curator dashboard analytics: %v", err)
	}
	if quarterStatistics.CuratorPerformancePeriodDays != 90 {
		t.Fatalf("90-day dashboard period = %d, want 90", quarterStatistics.CuratorPerformancePeriodDays)
	}
	for _, item := range quarterStatistics.CuratorPerformance {
		if item.CuratorStaffID == curatorID && item.ReviewsCount != 3 {
			t.Fatalf("90-day curator metrics omitted older reviews: %+v", item)
		}
	}
	if len(adminStatistics.RecentRegistrations) != 4 ||
		adminStatistics.RecentRegistrations[0].ID != studentToday.id ||
		adminStatistics.RecentRegistrations[1].ID != studentWeek.id {
		t.Fatalf("unexpected latest global registrations: %+v", adminStatistics.RecentRegistrations)
	}
	if adminStatistics.Registrations.Today != 1 || adminStatistics.Registrations.Week != 2 ||
		adminStatistics.Registrations.Month != 3 || adminStatistics.Registrations.Year != 4 {
		t.Fatalf("unexpected global registration totals: %+v", adminStatistics.Registrations)
	}
	if len(adminStatistics.RegistrationSeries.Day) != 6 ||
		len(adminStatistics.RegistrationSeries.Week) != 7 ||
		len(adminStatistics.RegistrationSeries.Month) != 5 ||
		len(adminStatistics.RegistrationSeries.Year) != 12 {
		t.Fatalf("registration chart series has unexpected bucket counts: %+v", adminStatistics.RegistrationSeries)
	}
	if adminStatistics.RegistrationSeries.Day[2].Count != 1 ||
		adminStatistics.RegistrationSeries.Week[2].Count != 1 ||
		adminStatistics.RegistrationSeries.Week[5].Count != 1 ||
		adminStatistics.RegistrationSeries.Month[0].Count != 1 ||
		adminStatistics.RegistrationSeries.Month[2].Count != 2 ||
		adminStatistics.RegistrationSeries.Year[9].Count != 1 ||
		adminStatistics.RegistrationSeries.Year[11].Count != 3 {
		t.Fatalf("registration chart bucket values do not match calendar periods: %+v", adminStatistics.RegistrationSeries)
	}
	if adminStatistics.Learning.ActiveParticipants != 3 ||
		adminStatistics.Learning.NotLearningParticipants != 1 ||
		adminStatistics.Learning.CompletedLessonParticipants != 2 ||
		adminStatistics.Learning.CompletedCourseParticipants != 1 {
		t.Fatalf("unexpected learning summary: %+v", adminStatistics.Learning)
	}
	if len(adminStatistics.Distributions.ParticipantStatus) != 3 ||
		adminStatistics.Distributions.ParticipantStatus[0].Count != 2 ||
		adminStatistics.Distributions.ParticipantStatus[1].Count != 1 ||
		adminStatistics.Distributions.ParticipantStatus[2].Count != 1 {
		t.Fatalf("unexpected participant status distribution: %+v", adminStatistics.Distributions.ParticipantStatus)
	}
	if len(adminStatistics.Distributions.CuratorAssignments) != 2 ||
		adminStatistics.Distributions.CuratorAssignments[0].Count != 3 ||
		adminStatistics.Distributions.CuratorAssignments[1].Count != 1 {
		t.Fatalf("unexpected curator assignment donut data: %+v", adminStatistics.Distributions.CuratorAssignments)
	}
	if len(adminStatistics.Distributions.CourseModes) != 2 ||
		adminStatistics.Distributions.CourseModes[0].Count != 1 ||
		adminStatistics.Distributions.CourseModes[1].Count != 2 {
		t.Fatalf("unexpected course mode donut data: %+v", adminStatistics.Distributions.CourseModes)
	}
	if adminStatistics.CourseProgress.Participants != 3 ||
		adminStatistics.CourseProgress.Courses != 2 ||
		adminStatistics.CourseProgress.TotalLessons != 5 ||
		adminStatistics.CourseProgress.CompletedLessons != 1 ||
		adminStatistics.CourseProgress.Percentage != 20 ||
		len(adminStatistics.CourseProgress.ByCourse) != 2 {
		t.Fatalf("unexpected global course progress: %+v", adminStatistics.CourseProgress)
	}

	curatorStatistics, err := repository.GetDashboardStatistics(ctx, curatorID, now, "Europe/Amsterdam")
	if err != nil {
		t.Fatalf("get curator dashboard analytics: %v", err)
	}
	if curatorStatistics.Scope != "assigned_students" || curatorStatistics.Participants.Total != 2 {
		t.Fatalf("curator statistics escaped the assigned student scope: %+v", curatorStatistics)
	}
	if len(curatorStatistics.LessonCompletionSeries) != 14 ||
		curatorStatistics.LessonCompletionSeries[12].Count != 1 {
		t.Fatalf("curator lesson completion series escaped the assigned student scope: %+v", curatorStatistics.LessonCompletionSeries)
	}
	if curatorStatistics.CuratorPerformancePeriodDays != 30 {
		t.Fatalf("curator response lost the default performance period: %+v", curatorStatistics)
	}
	if curatorStatistics.CuratorPerformance != nil {
		t.Fatalf("curator received the global curator performance report: %+v", curatorStatistics.CuratorPerformance)
	}
	if len(curatorStatistics.RecentRegistrations) != 2 ||
		curatorStatistics.RecentRegistrations[0].ID != studentToday.id ||
		curatorStatistics.RecentRegistrations[1].ID != studentWeek.id {
		t.Fatalf("curator recent registrations escaped current assignments: %+v", curatorStatistics.RecentRegistrations)
	}
	if curatorStatistics.Registrations.Today != 1 || curatorStatistics.Registrations.Week != 2 ||
		curatorStatistics.Registrations.Month != 2 || curatorStatistics.Registrations.Year != 2 {
		t.Fatalf("unexpected curator registration totals: %+v", curatorStatistics.Registrations)
	}
	if curatorStatistics.CourseProgress.Participants != 2 ||
		curatorStatistics.CourseProgress.Courses != 1 ||
		curatorStatistics.CourseProgress.TotalLessons != 4 ||
		curatorStatistics.CourseProgress.CompletedLessons != 1 ||
		curatorStatistics.CourseProgress.Percentage != 25 ||
		len(curatorStatistics.CourseProgress.ByCourse) != 1 {
		t.Fatalf("curator course progress included another curator's student: %+v", curatorStatistics.CourseProgress)
	}
	if curatorStatistics.Distributions.CuratorAssignments != nil {
		t.Fatalf("curator received the global curator assignment distribution: %+v", curatorStatistics.Distributions)
	}
	if len(curatorStatistics.Distributions.CourseModes) != 2 ||
		curatorStatistics.Distributions.CourseModes[0].Count != 1 ||
		curatorStatistics.Distributions.CourseModes[1].Count != 1 {
		t.Fatalf("unexpected curator course mode distribution: %+v", curatorStatistics.Distributions.CourseModes)
	}
	if curatorStatistics.Learning.ActiveParticipants != 2 ||
		curatorStatistics.Learning.NotLearningParticipants != 0 {
		t.Fatalf("unexpected scoped learning activity: %+v", curatorStatistics.Learning)
	}
}
