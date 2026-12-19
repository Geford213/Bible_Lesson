package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueryPerformanceIndexesAreReversible(t *testing.T) {
	directory := filepath.Join("..", "..", "..", "db", "migrations")
	upPath := filepath.Join(directory, "000041_query_index_alignment.up.sql")
	downPath := filepath.Join(directory, "000041_query_index_alignment.down.sql")

	upContent, err := os.ReadFile(upPath)
	if err != nil {
		t.Fatalf("read query-index up migration: %v", err)
	}
	for _, required := range []string{
		"course_enrollments_student_course_latest_idx",
		"ON public.course_enrollments (student_id, course_id, run_number DESC, id DESC)",
		"WHERE status NOT IN ('cancelled', 'superseded')",
		"DROP INDEX public.answer_attempts_history_idx",
		"ON public.answer_attempts (enrollment_id, question_id, created_at DESC, id DESC)",
	} {
		if !strings.Contains(string(upContent), required) {
			t.Errorf("query-index up migration is missing %q", required)
		}
	}

	downContent, err := os.ReadFile(downPath)
	if err != nil {
		t.Fatalf("read query-index down migration: %v", err)
	}
	for _, required := range []string{
		"DROP INDEX public.course_enrollments_student_course_latest_idx",
		"DROP INDEX public.answer_attempts_history_idx",
		"ON public.answer_attempts (enrollment_id, question_id, created_at DESC)",
	} {
		if !strings.Contains(string(downContent), required) {
			t.Errorf("query-index down migration is missing %q", required)
		}
	}
}
