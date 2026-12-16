package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestStudentPersonalDataExportAndDeleteAreOwnerScoped(t *testing.T) {
	adminPool := integrationPool(t)
	runtimePool := roleRegressionPool(t, "RUNTIME_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var studentA, studentB int64
	for i, destination := range []*int64{&studentA, &studentB} {
		name := "Privacy student A"
		if i == 1 {
			name = "Privacy student B"
		}
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO students (telegram_id, display_name)
			VALUES ($1, $2) RETURNING id
		`, time.Now().UnixNano()+int64(i), name).Scan(destination); err != nil {
			t.Fatalf("create student %d: %v", i, err)
		}
	}
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO audit_events (action, entity_type, entity_id, details)
		VALUES ('privacy-export-test', 'student', $1, '{"source":"privacy integration test"}'::jsonb)
	`, studentA); err != nil {
		t.Fatalf("create student-linked audit event: %v", err)
	}

	var courseID, lessonID, lessonVersionID, questionID, optionID int64
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO courses (slug, title, status, published_at)
		VALUES ($1, 'Privacy export course', 'published', now())
		RETURNING id
	`, "privacy-export-"+suffix).Scan(&courseID); err != nil {
		t.Fatalf("create shared course: %v", err)
	}
	if err := adminPool.QueryRow(ctx, `INSERT INTO lessons DEFAULT VALUES RETURNING id`).Scan(&lessonID); err != nil {
		t.Fatalf("create lesson: %v", err)
	}
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO course_lessons (course_id, lesson_id, position)
		VALUES ($1, $2, 1)
	`, courseID, lessonID); err != nil {
		t.Fatalf("add lesson to course: %v", err)
	}
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO lesson_versions (lesson_id, version_number, title, description, status)
		VALUES ($1, 1, 'Privacy lesson', 'Shared lesson description', 'draft')
		RETURNING id
	`, lessonID).Scan(&lessonVersionID); err != nil {
		t.Fatalf("create lesson version: %v", err)
	}
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer)
		VALUES ($1, 1, 'Personal answer question?', 'A sample expected answer.')
		RETURNING id
	`, lessonVersionID).Scan(&questionID); err != nil {
		t.Fatalf("create question: %v", err)
	}
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO question_options (question_id, option_key, option_text, sort_order)
		VALUES ($1, 'a', 'Selected private option', 1)
		RETURNING id
	`, questionID).Scan(&optionID); err != nil {
		t.Fatalf("create question option: %v", err)
	}

	type studentFixture struct {
		runID              int64
		lessonEnrollmentID int64
		conversationID     int64
		messageID          int64
	}
	fixtures := map[int64]studentFixture{}
	for _, studentID := range []int64{studentA, studentB} {
		var fixture studentFixture
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO course_enrollments (student_id, course_id, run_number, mode, status)
			VALUES ($1, $2, 1, 'ai', 'in_progress')
			RETURNING id
		`, studentID, courseID).Scan(&fixture.runID); err != nil {
			t.Fatalf("create course enrollment for student %d: %v", studentID, err)
		}
		if _, err := adminPool.Exec(ctx, `
			INSERT INTO course_enrollment_lessons
				(course_enrollment_id, lesson_id, lesson_version_id, position)
			VALUES ($1, $2, $3, 1)
		`, fixture.runID, lessonID, lessonVersionID); err != nil {
			t.Fatalf("create curriculum snapshot for student %d: %v", studentID, err)
		}
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO lesson_enrollments
				(student_id, lesson_id, lesson_version_id, mode, status, course_enrollment_id, started_at)
			VALUES ($1, $2, $3, 'ai', 'in_progress', $4, now())
			RETURNING id
		`, studentID, lessonID, lessonVersionID, fixture.runID).Scan(&fixture.lessonEnrollmentID); err != nil {
			t.Fatalf("create lesson enrollment for student %d: %v", studentID, err)
		}
		if _, err := adminPool.Exec(ctx, `
			INSERT INTO student_chat_modes (student_id, chat_mode_enabled)
			VALUES ($1, TRUE)
		`, studentID); err != nil {
			t.Fatalf("create chat mode for student %d: %v", studentID, err)
		}
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO conversations (student_id, status)
			VALUES ($1, 'active')
			RETURNING id
		`, studentID).Scan(&fixture.conversationID); err != nil {
			t.Fatalf("create conversation for student %d: %v", studentID, err)
		}
		var participantID int64
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO conversation_participants (conversation_id, student_id)
			VALUES ($1, $2) RETURNING id
		`, fixture.conversationID, studentID).Scan(&participantID); err != nil {
			t.Fatalf("create participant for student %d: %v", studentID, err)
		}
		message := "Private message for student A"
		if studentID == studentB {
			message = "Do not export student B message"
		}
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO conversation_messages
				(conversation_id, sender_participant_id, message_type, body_text)
			VALUES ($1, $2, 'text', $3)
			RETURNING id
		`, fixture.conversationID, participantID, message).Scan(&fixture.messageID); err != nil {
			t.Fatalf("create message for student %d: %v", studentID, err)
		}
		if _, err := adminPool.Exec(ctx, `
			INSERT INTO conversation_message_reads (message_id, participant_id, conversation_id)
			VALUES ($1, $2, $3)
		`, fixture.messageID, participantID, fixture.conversationID); err != nil {
			t.Fatalf("create message read for student %d: %v", studentID, err)
		}
		fixtures[studentID] = fixture
	}

	var answerID, attemptID int64
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO student_answers (enrollment_id, lesson_version_id, question_id, answer_text)
		VALUES ($1, $2, $3, 'My private written answer')
		RETURNING id
	`, fixtures[studentA].lessonEnrollmentID, lessonVersionID, questionID).Scan(&answerID); err != nil {
		t.Fatalf("create student A answer: %v", err)
	}
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO student_answer_options (answer_id, question_id, option_id)
		VALUES ($1, $2, $3)
	`, answerID, questionID, optionID); err != nil {
		t.Fatalf("create student A selected option: %v", err)
	}
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO answer_attempts
			(answer_id, enrollment_id, lesson_version_id, question_id, submitted_answer_text)
		VALUES ($1, $2, $3, $4, 'Submitted private answer attempt')
		RETURNING id
	`, answerID, fixtures[studentA].lessonEnrollmentID, lessonVersionID, questionID).Scan(&attemptID); err != nil {
		t.Fatalf("create student A answer attempt: %v", err)
	}
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO answer_attempt_options (attempt_id, question_id, option_id)
		VALUES ($1, $2, $3)
	`, attemptID, questionID, optionID); err != nil {
		t.Fatalf("create student A attempt option: %v", err)
	}
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO ai_operations
			(answer_attempt_id, provider, model, operation_type, status, input_tokens, output_tokens, completed_at)
		VALUES ($1, 'privacy-test-provider', 'privacy-test-model', 'answer-evaluation', 'succeeded', 12, 8, now())
	`, attemptID); err != nil {
		t.Fatalf("create student A AI operation: %v", err)
	}

	if _, err := adminPool.Exec(ctx, `
		INSERT INTO conversation_message_deliveries (message_id, channel, recipient_chat_id)
		VALUES ($1, 'telegram', $2)
	`, fixtures[studentA].messageID, time.Now().UnixNano()); err != nil {
		t.Fatalf("create student A message delivery: %v", err)
	}
	now := time.Now().UTC()
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO conversation_response_waits
			(conversation_id, student_message_id, generation, opened_at,
			 first_reminder_at, second_reminder_at, escalation_at)
		VALUES ($1, $2, 1, $3::timestamptz,
		        $3::timestamptz + interval '4 hours',
		        $3::timestamptz + interval '24 hours',
		        $3::timestamptz + interval '48 hours')
	`, fixtures[studentA].conversationID, fixtures[studentA].messageID, now); err != nil {
		t.Fatalf("create student A response wait: %v", err)
	}

	repository := NewStudentRepository(runtimePool)
	exported, err := repository.ExportPersonalData(ctx, studentA)
	if err != nil {
		t.Fatalf("export student A personal data: %v", err)
	}
	if !json.Valid(exported) {
		t.Fatalf("export is not valid JSON: %s", exported)
	}
	var document map[string]any
	if err := json.Unmarshal(exported, &document); err != nil {
		t.Fatalf("decode personal data export: %v", err)
	}
	profile, ok := document["profile"].(map[string]any)
	if !ok || profile["display_name"] != "Privacy student A" {
		t.Fatalf("exported profile does not belong to student A: %#v", document["profile"])
	}
	for _, key := range []string{
		"audit_events", "chat_modes", "course_enrollments", "course_enrollment_lessons",
		"lesson_enrollments", "answers", "answer_attempts", "ai_operations",
		"conversations", "conversation_participants", "conversation_messages",
		"conversation_message_reads", "conversation_message_deliveries", "conversation_response_waits",
	} {
		if _, exists := document[key]; !exists {
			t.Errorf("export is missing %q", key)
		}
	}
	for _, privateValue := range []string{"Privacy student B", "Do not export student B message"} {
		if strings.Contains(string(exported), privateValue) {
			t.Fatalf("student A export contains another student's data %q", privateValue)
		}
	}
	if !strings.Contains(string(exported), "Private message for student A") ||
		!strings.Contains(string(exported), "My private written answer") ||
		!strings.Contains(string(exported), "Selected private option") ||
		!strings.Contains(string(exported), "privacy-test-provider") ||
		!strings.Contains(string(exported), "privacy-export-test") {
		t.Fatalf("export omitted the conversation message, answer, selected option or AI usage metadata: %s", exported)
	}
	if !strings.Contains(string(exported), "Privacy export course") {
		t.Fatalf("export omitted the course title: %s", exported)
	}

	if err := repository.DeletePersonalData(ctx, studentA); err != nil {
		t.Fatalf("delete student A personal data: %v", err)
	}

	checks := []struct {
		name  string
		query string
	}{
		{"student profile", "SELECT count(*) FROM students WHERE id = $1"},
		{"chat mode", "SELECT count(*) FROM student_chat_modes WHERE student_id = $1"},
		{"course enrollment", "SELECT count(*) FROM course_enrollments WHERE student_id = $1"},
		{"course curriculum snapshot", `SELECT count(*) FROM course_enrollment_lessons cel
			JOIN course_enrollments ce ON ce.id = cel.course_enrollment_id WHERE ce.student_id = $1`},
		{"lesson enrollment", "SELECT count(*) FROM lesson_enrollments WHERE student_id = $1"},
		{"student answer", `SELECT count(*) FROM student_answers a JOIN lesson_enrollments le
			ON le.id = a.enrollment_id AND le.lesson_version_id = a.lesson_version_id WHERE le.student_id = $1`},
		{"answer attempt", `SELECT count(*) FROM answer_attempts a JOIN lesson_enrollments le
			ON le.id = a.enrollment_id AND le.lesson_version_id = a.lesson_version_id WHERE le.student_id = $1`},
		{"selected answer option", `SELECT count(*) FROM student_answer_options selected
			JOIN student_answers answer ON answer.id = selected.answer_id
			JOIN lesson_enrollments le ON le.id = answer.enrollment_id
			WHERE le.student_id = $1`},
		{"selected attempt option", `SELECT count(*) FROM answer_attempt_options selected
			JOIN answer_attempts attempt ON attempt.id = selected.attempt_id
			JOIN lesson_enrollments le ON le.id = attempt.enrollment_id
			WHERE le.student_id = $1`},
		{"conversation", "SELECT count(*) FROM conversations WHERE student_id = $1"},
		{"conversation participant", `SELECT count(*) FROM conversation_participants p
			JOIN conversations c ON c.id = p.conversation_id WHERE c.student_id = $1`},
		{"conversation message", `SELECT count(*) FROM conversation_messages m
			JOIN conversations c ON c.id = m.conversation_id WHERE c.student_id = $1`},
		{"conversation message read", `SELECT count(*) FROM conversation_message_reads r
			JOIN conversations c ON c.id = r.conversation_id WHERE c.student_id = $1`},
		{"conversation delivery", `SELECT count(*) FROM conversation_message_deliveries d
			JOIN conversation_messages m ON m.id = d.message_id
			JOIN conversations c ON c.id = m.conversation_id WHERE c.student_id = $1`},
		{"conversation response wait", `SELECT count(*) FROM conversation_response_waits w
			JOIN conversations c ON c.id = w.conversation_id WHERE c.student_id = $1`},
	}
	for _, check := range checks {
		var count int
		if err := adminPool.QueryRow(ctx, check.query, studentA).Scan(&count); err != nil {
			t.Errorf("check deleted %s: %v", check.name, err)
			continue
		}
		if count != 0 {
			t.Errorf("after deletion %s rows = %d, want 0", check.name, count)
		}
	}

	var survivingStudents, survivingRuns, survivingConversations, survivingMessages int
	if err := adminPool.QueryRow(ctx, "SELECT count(*) FROM students WHERE id = $1", studentB).Scan(&survivingStudents); err != nil {
		t.Fatal(err)
	}
	if err := adminPool.QueryRow(ctx, "SELECT count(*) FROM course_enrollments WHERE student_id = $1", studentB).Scan(&survivingRuns); err != nil {
		t.Fatal(err)
	}
	if err := adminPool.QueryRow(ctx, "SELECT count(*) FROM conversations WHERE student_id = $1", studentB).Scan(&survivingConversations); err != nil {
		t.Fatal(err)
	}
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM conversation_messages m
		JOIN conversations c ON c.id = m.conversation_id WHERE c.student_id = $1`, studentB).Scan(&survivingMessages); err != nil {
		t.Fatal(err)
	}
	if survivingStudents != 1 || survivingRuns != 1 || survivingConversations != 1 || survivingMessages != 1 {
		t.Fatalf("student B's records changed: students=%d runs=%d conversations=%d messages=%d",
			survivingStudents, survivingRuns, survivingConversations, survivingMessages)
	}

	var sharedContentCount int
	if err := adminPool.QueryRow(ctx, "SELECT count(*) FROM courses WHERE id = $1", courseID).Scan(&sharedContentCount); err != nil {
		t.Fatal(err)
	}
	if sharedContentCount != 1 {
		t.Fatalf("shared course content was deleted with student data")
	}
}
