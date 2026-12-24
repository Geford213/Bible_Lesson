package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrationsHaveMatchingDirections(t *testing.T) {
	directory := filepath.Join("..", "..", "..", "db", "migrations")
	upFiles, err := filepath.Glob(filepath.Join(directory, "*.up.sql"))
	if err != nil {
		t.Fatalf("найти up-миграции: %v", err)
	}
	if len(upFiles) == 0 {
		t.Fatal("не найдено ни одной up-миграции")
	}

	for _, upPath := range upFiles {
		base := strings.TrimSuffix(upPath, ".up.sql")
		downPath := base + ".down.sql"
		if info, err := os.Stat(downPath); err != nil || info.IsDir() {
			t.Errorf("для %s отсутствует down-миграция %s", filepath.Base(upPath), filepath.Base(downPath))
		}
		content, err := os.ReadFile(upPath)
		if err != nil {
			t.Fatalf("прочитать %s: %v", upPath, err)
		}
		required := []string{}
		switch {
		case strings.HasPrefix(filepath.Base(upPath), "000001_"):
			required = []string{
				"CREATE TABLE students",
				"CREATE TABLE lesson_versions",
				"CREATE TABLE lesson_questions",
				"CREATE TABLE lesson_enrollments",
				"CREATE TABLE student_answers",
				"CREATE TABLE answer_attempts",
				"CREATE TABLE conversations",
				"CREATE TABLE ai_operations",
				"CREATE TABLE audit_events",
				"FOREIGN KEY",
				"UNIQUE",
			}
		case strings.HasPrefix(filepath.Base(upPath), "000002_"):
			required = []string{
				"ALTER TABLE answer_attempts",
				"evaluation_result",
				"uncertain",
			}
		case strings.HasPrefix(filepath.Base(upPath), "000014_"):
			required = []string{
				"RENAME COLUMN code TO legacy_code",
				"ALTER COLUMN legacy_code DROP NOT NULL",
				"ADD COLUMN code TEXT",
				"UPDATE staff_referral_codes",
				"staff_referral_codes_short_code_key",
				"^c_[1-9][0-9]*$",
			}
		case strings.HasPrefix(filepath.Base(upPath), "000013_"):
			required = []string{
				"CREATE TABLE staff_referral_codes",
				"REFERENCES staff_accounts(id)",
				"code TEXT NOT NULL UNIQUE",
				"created_at TIMESTAMPTZ NOT NULL DEFAULT now()",
				"CHECK (code ~ '^c_[A-Za-z0-9_-]{43}$')",
			}
		case strings.HasPrefix(filepath.Base(upPath), "000032_"):
			required = []string{
				"ADD COLUMN curator_only_code TEXT",
				"UPDATE staff_referral_codes",
				"gen_random_uuid()",
				"^k_[0-9a-f]{62}$",
				"ADD COLUMN course_mode_policy TEXT NOT NULL DEFAULT 'choice'",
				"course_mode_policy IN ('choice', 'curator_only')",
			}
		case strings.HasPrefix(filepath.Base(upPath), "000022_"):
			required = []string{
				"DROP CONSTRAINT staff_referral_codes_code_format_check",
				"left(code, 64)",
				"^c_[0-9a-f]{62}$",
			}
			downPath := filepath.Join(directory, "000022_telegram_start_parameter_length.down.sql")
			downContent, readErr := os.ReadFile(downPath)
			if readErr != nil {
				t.Fatalf("прочитать необратимую down-миграцию: %v", readErr)
			}
			if !strings.Contains(string(downContent), "intentionally irreversible") ||
				!strings.Contains(string(downContent), "RAISE EXCEPTION") {
				t.Errorf("000022 down-миграция должна запрещать возврат к неработающей длине deep link")
			}
		case strings.HasPrefix(filepath.Base(upPath), "000021_"):
			required = []string{
				"DROP CONSTRAINT staff_referral_codes_code_format_check",
				"gen_random_uuid()",
				"^c_[0-9a-f]{64}$",
			}
			downPath := filepath.Join(directory, "000021_secure_staff_referral_codes.down.sql")
			downContent, readErr := os.ReadFile(downPath)
			if readErr != nil {
				t.Fatalf("прочитать необратимую down-миграцию: %v", readErr)
			}
			if !strings.Contains(string(downContent), "intentionally irreversible") ||
				!strings.Contains(string(downContent), "RAISE EXCEPTION") {
				t.Errorf("000021 down-миграция должна запрещать возврат к предсказуемым кодам")
			}
		case strings.HasPrefix(filepath.Base(upPath), "000016_"):
			required = []string{
				"ADD COLUMN staff_label TEXT",
				"students_staff_label_length_chk",
				"length(btrim(staff_label)) BETWEEN 1 AND 120",
			}
		case strings.HasPrefix(filepath.Base(upPath), "000027_"):
			required = []string{
				"staff_accounts_mfa_secret_not_null_chk",
				"mfa_enabled = FALSE",
				"mfa_secret_ciphertext IS NOT NULL",
				"staff_mfa_enroll_secret_not_null_chk",
				"challenge_type <> 'enroll'",
				"pending_secret_ciphertext IS NOT NULL",
				"DELETE FROM staff_mfa_challenges",
				"RAISE EXCEPTION",
			}
			downContent, readErr := os.ReadFile(downPath)
			if readErr != nil {
				t.Fatalf("прочитать down-миграцию MFA constraints: %v", readErr)
			}
			for _, item := range []string{
				"DROP CONSTRAINT IF EXISTS staff_mfa_enroll_secret_not_null_chk",
				"DROP CONSTRAINT IF EXISTS staff_accounts_mfa_secret_not_null_chk",
			} {
				if !strings.Contains(string(downContent), item) {
					t.Errorf("%s не содержит %q", filepath.Base(downPath), item)
				}
			}
		case strings.HasPrefix(filepath.Base(upPath), "000012_"):
			required = []string{
				"CREATE TABLE course_enrollments",
				"CREATE TABLE course_enrollment_lessons",
				"CREATE TABLE answer_attempt_reviews",
				"course_enrollments_one_active_uq",
				"status IN ('awaiting_curator', 'in_progress', 'paused')",
				"superseded",
				"prevent_course_enrollment_mode_change",
				"validate_course_lesson_enrollment",
				"student_curator_assignments",
				"lesson_enrollments",
				"count(DISTINCT le.lesson_id)",
				"all_lessons_completed THEN 'completed'",
				"safe_legacy_students AS",
				"HAVING count(DISTINCT le.mode) > 1",
				"HAVING count(*) > 1",
			}
		case strings.HasPrefix(filepath.Base(upPath), "000037_"):
			required = []string{
				"LOCK TABLE public.course_enrollments, public.course_enrollment_lessons, public.course_lessons",
				"course_enrollments_id_course_uq",
				"course_enrollment_lessons_course_enrollment_fk",
				"course_enrollment_lessons_course_lesson_fk",
				"UPDATE public.course_enrollment_lessons",
				"CREATE FUNCTION public.set_course_enrollment_lesson_course_id",
				"FOR KEY SHARE",
			}
			downContent, readErr := os.ReadFile(filepath.Join(directory, "000037_course_enrollment_lesson_course_integrity.down.sql"))
			if readErr != nil {
				t.Fatalf("прочитать down-миграцию целостности снимка курса: %v", readErr)
			}
			for _, item := range []string{
				"DROP FUNCTION IF EXISTS public.set_course_enrollment_lesson_course_id()",
				"DROP CONSTRAINT IF EXISTS course_enrollment_lessons_course_enrollment_fk",
				"DROP COLUMN IF EXISTS course_id",
				"DROP CONSTRAINT IF EXISTS course_enrollments_id_course_uq",
			} {
				if !strings.Contains(string(downContent), item) {
					t.Errorf("000037 down-миграция не содержит %q", item)
				}
			}
		case strings.HasPrefix(filepath.Base(upPath), "000038_"):
			required = []string{
				"LOCK TABLE public.courses IN SHARE ROW EXCLUSIVE MODE",
				"courses_publication_timestamp_chk",
				"status = 'draft' AND published_at IS NULL",
				"status IN ('published', 'archived') AND published_at IS NOT NULL",
				"Cannot enforce course publication timestamp consistency",
				"RAISE EXCEPTION",
			}
			downContent, readErr := os.ReadFile(filepath.Join(directory, "000038_course_publication_timestamp_consistency.down.sql"))
			if readErr != nil {
				t.Fatalf("прочитать down-миграцию согласованности публикации курса: %v", readErr)
			}
			if !strings.Contains(string(downContent), "DROP CONSTRAINT IF EXISTS courses_publication_timestamp_chk") {
				t.Errorf("000038 down-миграция не удаляет courses_publication_timestamp_chk")
			}
		case strings.HasPrefix(filepath.Base(upPath), "000039_"):
			required = []string{
				"LOCK TABLE public.conversation_message_deliveries IN SHARE ROW EXCLUSIVE MODE",
				"conversation_message_deliveries_sent_recipient_staff_check",
				"channel <> 'telegram'",
				"delivery_status = 'sent'",
				"recipient_staff_id IS NOT NULL",
				"RAISE EXCEPTION",
			}
			downContent, readErr := os.ReadFile(filepath.Join(directory, "000039_conversation_delivery_sent_recipient_integrity.down.sql"))
			if readErr != nil {
				t.Fatalf("прочитать down-миграцию целостности адресата доставки: %v", readErr)
			}
			if !strings.Contains(string(downContent), "DROP CONSTRAINT IF EXISTS conversation_message_deliveries_sent_recipient_staff_check") {
				t.Errorf("000039 down-миграция не удаляет ограничение адресата доставленного уведомления")
			}

		case strings.HasPrefix(filepath.Base(upPath), "000040_"):
			required = []string{
				"ADD COLUMN legacy_code_hmac BYTEA",
				"octet_length(legacy_code_hmac) = 32",
				"legacy_code IS NULL OR legacy_code_hmac IS NULL",
				"CREATE UNIQUE INDEX staff_referral_codes_legacy_code_hmac_uq",
			}
			downContent, readErr := os.ReadFile(filepath.Join(directory, "000040_staff_referral_legacy_code_hmac.down.sql"))
			if readErr != nil {
				t.Fatalf("прочитать необратимую down-миграцию HMAC старых реферальных кодов: %v", readErr)
			}
			if !strings.Contains(string(downContent), "intentionally irreversible") ||
				!strings.Contains(string(downContent), "RAISE EXCEPTION") {
				t.Errorf("000040 down-миграция должна запрещать потерю HMAC старых реферальных кодов")
			}

		case strings.HasPrefix(filepath.Base(upPath), "000047_"):
			required = []string{
				"CREATE TABLE public.integration_events_outbox",
				"CREATE TABLE public.analytics_events",
				"FOR UPDATE SKIP LOCKED",
				"SECURITY DEFINER",
				"students_analytics_event_trg",
				"student_curator_assignments_analytics_event_trg",
				"course_enrollments_analytics_event_trg",
				"lesson_enrollments_analytics_event_trg",
				"answer_attempts_analytics_event_trg",
				"answer_attempt_reviews_analytics_event_trg",
				"conversation_messages_analytics_event_trg",
				"REVOKE ALL ON TABLE public.integration_events_outbox FROM PUBLIC, bible_runtime, bible_system",
				"GRANT UPDATE (processed_at) ON TABLE public.integration_events_outbox TO bible_system",
				"GRANT SELECT, INSERT ON TABLE public.analytics_events TO bible_system",
			}
			downContent, readErr := os.ReadFile(filepath.Join(directory, "000047_analytics_integration_outbox.down.sql"))
			if readErr != nil {
				t.Fatalf("прочитать down-миграцию Analytics outbox: %v", readErr)
			}
			for _, item := range []string{
				"DROP FUNCTION IF EXISTS public.capture_analytics_event()",
				"DROP FUNCTION IF EXISTS public.append_integration_event",
				"DROP TABLE IF EXISTS public.analytics_events",
				"DROP TABLE IF EXISTS public.integration_events_outbox",
			} {
				if !strings.Contains(string(downContent), item) {
					t.Errorf("000047 down-миграция не содержит %q", item)
				}
			}
		}
		for _, item := range required {
			if !strings.Contains(string(content), item) {
				t.Errorf("%s не содержит обязательный элемент %q", filepath.Base(upPath), item)
			}
		}
		if strings.HasPrefix(filepath.Base(upPath), "000012_") {
			snapshotAt := strings.Index(string(content), "INSERT INTO course_enrollment_lessons")
			linkAt := strings.Index(string(content), "UPDATE lesson_enrollments le")
			triggerAt := strings.Index(string(content), "CREATE TRIGGER lesson_enrollments_course_consistency_trg")
			if snapshotAt < 0 || linkAt < 0 || triggerAt < 0 ||
				snapshotAt > linkAt || linkAt > triggerAt {
				t.Errorf("%s должен сначала создать снимок курса, затем привязать старые уроки и только потом включить триггер целостности",
					filepath.Base(upPath))
			}
		}
	}
}

func TestSeparateRuntimeSystemRolesRollbackDoesNotRestoreUserSettableGlobalAccess(t *testing.T) {
	directory := filepath.Join("..", "..", "..", "db", "migrations")
	downPath := filepath.Join(directory, "000036_separate_runtime_system_rls_roles.down.sql")
	downContent, err := os.ReadFile(downPath)
	if err != nil {
		t.Fatalf("read runtime/system role rollback migration: %v", err)
	}

	content := string(downContent)
	if strings.Contains(content, "app.rls_system_access") {
		t.Fatal("000036 down migration must not restore the user-settable global RLS access switch")
	}

	required := []string{
		"SELECT current_user IN ('bible_system', 'bible_migrator')",
		"current_setting('app.rls_student_id', true)",
		"current_setting('app.rls_telegram_id', true)",
		"GRANT EXECUTE ON FUNCTION public.app_rls_can_access_student(BIGINT, BIGINT)",
		"TO bible_runtime",
	}
	for _, fragment := range required {
		if !strings.Contains(content, fragment) {
			t.Errorf("000036 down migration is missing secure access predicate %q", fragment)
		}
	}
}
