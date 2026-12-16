package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudentPersonalDataPrivacyMigrationLimitsDeletePrivileges(t *testing.T) {
	directory := filepath.Join("..", "..", "..", "db", "migrations")
	up, err := os.ReadFile(filepath.Join(directory, "000031_student_personal_data_privacy.up.sql"))
	if err != nil {
		t.Fatalf("read student privacy up migration: %v", err)
	}
	down, err := os.ReadFile(filepath.Join(directory, "000031_student_personal_data_privacy.down.sql"))
	if err != nil {
		t.Fatalf("read student privacy down migration: %v", err)
	}

	required := []string{
		"GRANT DELETE ON TABLE",
		"public.students",
		"public.student_chat_modes",
		"public.student_curator_assignments",
		"public.course_enrollments",
		"public.course_enrollment_lessons",
		"public.lesson_enrollments",
		"public.student_answers",
		"public.student_answer_options",
		"public.answer_attempts",
		"public.answer_attempt_options",
		"public.answer_attempt_reviews",
		"public.conversations",
		"public.conversation_participants",
		"public.conversation_messages",
		"public.conversation_message_reads",
		"public.conversation_message_deliveries",
		"public.conversation_response_waits",
		"bible_runtime",
		"RAISE EXCEPTION",
	}
	for _, fragment := range required {
		if !strings.Contains(string(up), fragment) {
			t.Errorf("up migration is missing %q", fragment)
		}
	}

	if !strings.Contains(string(down), "REVOKE DELETE ON TABLE") ||
		!strings.Contains(string(down), "FROM bible_runtime") {
		t.Fatal("down migration must revoke the student-erasure DELETE grants from bible_runtime")
	}
	if strings.Contains(string(down), "GRANT DELETE") {
		t.Fatal("down migration must not grant DELETE privileges")
	}
	if strings.Contains(string(down), "public.student_answer_options") {
		t.Fatal("down migration must preserve the DELETE privilege granted by migration 000026")
	}
}
