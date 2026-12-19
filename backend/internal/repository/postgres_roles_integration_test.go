package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func roleRegressionPool(t *testing.T, envName string) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv(envName)
	if dsn == "" {
		t.Skipf("%s is not set; PostgreSQL role regression requires the CI role-specific DSNs", envName)
	}

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse %s: %v", envName, err)
	}
	requireTestDatabaseName(t, config.ConnConfig.Database)
	config.MaxConns = 2
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatalf("create %s connection pool: %v", envName, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("connect using %s: %v", envName, err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// TestRuntimeRoleCannotAccessMigrationLedgerAndKeepsApplicationCRUD exercises
// the actual PostgreSQL ACLs using separate runtime, migrator and bootstrap
// connections. The CI job provisions the roles and applies all migrations
// before running Go integration tests.
func TestRuntimeRoleCannotAccessMigrationLedgerAndKeepsApplicationCRUD(t *testing.T) {
	adminPool := roleRegressionPool(t, "TEST_DATABASE_URL")
	runtimePool := roleRegressionPool(t, "RUNTIME_DATABASE_URL")
	systemPool := roleRegressionPool(t, "SYSTEM_DATABASE_URL")
	migratorPool := roleRegressionPool(t, "MIGRATIONS_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var ledgerOwner string
	if err := adminPool.QueryRow(ctx, `
		SELECT pg_get_userbyid(relowner)
		FROM pg_class
		WHERE oid = 'public.schema_migrations'::regclass
	`).Scan(&ledgerOwner); err != nil {
		t.Fatalf("read schema_migrations owner: %v", err)
	}
	if ledgerOwner != "bible_migrator" {
		t.Fatalf("schema_migrations owner = %q, want bible_migrator", ledgerOwner)
	}

	var systemRoleIsolated bool
	if err := systemPool.QueryRow(ctx, `
		SELECT
		    current_user = 'bible_system'
		AND NOT role.rolsuper
		AND role.rolbypassrls
		AND pg_has_role(current_user, 'bible_runtime', 'USAGE')
		AND NOT pg_has_role('bible_runtime', 'bible_system', 'USAGE')
		AND has_table_privilege(current_user, 'public.students', 'SELECT')
		AND has_table_privilege(current_user, 'public.students', 'INSERT')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'SELECT')
		FROM pg_roles role
		WHERE role.rolname = current_user
	`).Scan(&systemRoleIsolated); err != nil {
		t.Fatalf("inspect trusted system role: %v", err)
	}
	if !systemRoleIsolated {
		t.Fatal("bible_system must be a non-superuser BYPASSRLS login inheriting runtime DML, without migration-ledger access")
	}

	var ledgerPrivilegesRevoked bool
	if err := runtimePool.QueryRow(ctx, `
		SELECT
		    NOT has_table_privilege(current_user, 'public.schema_migrations', 'SELECT')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'INSERT')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'UPDATE')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'DELETE')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'TRUNCATE')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'REFERENCES')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'TRIGGER')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'MAINTAIN')
		AND NOT has_any_column_privilege(current_user, 'public.schema_migrations', 'SELECT')
		AND NOT has_any_column_privilege(current_user, 'public.schema_migrations', 'INSERT')
		AND NOT has_any_column_privilege(current_user, 'public.schema_migrations', 'UPDATE')
		AND NOT has_any_column_privilege(current_user, 'public.schema_migrations', 'REFERENCES')
	`).Scan(&ledgerPrivilegesRevoked); err != nil {
		t.Fatalf("inspect runtime privileges on schema_migrations: %v", err)
	}
	if !ledgerPrivilegesRevoked {
		t.Fatal("bible_runtime still has table-level or column-level privileges on schema_migrations")
	}

	for _, attempt := range []struct {
		name  string
		query string
	}{
		{name: "SELECT", query: "SELECT * FROM public.schema_migrations"},
		{name: "INSERT", query: "INSERT INTO public.schema_migrations (version, dirty) VALUES (9223372036854775807, FALSE)"},
		{name: "UPDATE", query: "UPDATE public.schema_migrations SET dirty = TRUE WHERE version = -1"},
		{name: "DELETE", query: "DELETE FROM public.schema_migrations WHERE version = -1"},
	} {
		t.Run("runtime_denied_"+attempt.name, func(t *testing.T) {
			_, err := runtimePool.Exec(ctx, attempt.query)
			if err == nil {
				if attempt.name == "INSERT" {
					_, _ = migratorPool.Exec(ctx, "DELETE FROM public.schema_migrations WHERE version = 9223372036854775807")
				}
				t.Fatalf("bible_runtime unexpectedly executed %s on schema_migrations", attempt.name)
			}
			var postgresError *pgconn.PgError
			if !errors.As(err, &postgresError) || postgresError.Code != "42501" {
				t.Fatalf("%s failed with %v, want PostgreSQL insufficient_privilege (42501)", attempt.name, err)
			}
		})
	}

	// Runtime privileges are narrower than general CRUD. Migration 000031
	// grants student-owned DELETE operations, which remain restricted by RLS.
	var narrowACL bool
	if err := runtimePool.QueryRow(ctx, `
		SELECT
		    has_table_privilege(current_user, 'public.students', 'SELECT')
		AND has_table_privilege(current_user, 'public.students', 'INSERT')
		AND has_table_privilege(current_user, 'public.students', 'UPDATE')
		AND has_table_privilege(current_user, 'public.students', 'DELETE')
		AND has_table_privilege(current_user, 'public.audit_events', 'SELECT')
		AND has_table_privilege(current_user, 'public.audit_events', 'INSERT')
		AND NOT has_table_privilege(current_user, 'public.audit_events', 'UPDATE')
		AND NOT has_table_privilege(current_user, 'public.audit_events', 'DELETE')
		AND has_table_privilege(current_user, 'public.staff_roles', 'SELECT')
		AND NOT has_table_privilege(current_user, 'public.staff_roles', 'INSERT')
		AND NOT has_table_privilege(current_user, 'public.staff_roles', 'UPDATE')
		AND NOT has_table_privilege(current_user, 'public.staff_roles', 'DELETE')
		AND has_table_privilege(current_user, 'public.staff_accounts', 'SELECT')
		AND has_table_privilege(current_user, 'public.staff_accounts', 'INSERT')
		AND has_table_privilege(current_user, 'public.staff_accounts', 'UPDATE')
		AND NOT has_table_privilege(current_user, 'public.staff_accounts', 'DELETE')
		AND has_table_privilege(current_user, 'public.staff_role_assignments', 'SELECT')
		AND has_table_privilege(current_user, 'public.staff_role_assignments', 'INSERT')
		AND has_table_privilege(current_user, 'public.staff_role_assignments', 'UPDATE')
		AND NOT has_table_privilege(current_user, 'public.staff_role_assignments', 'DELETE')
		AND has_table_privilege(current_user, 'public.staff_sessions', 'SELECT')
		AND has_table_privilege(current_user, 'public.staff_sessions', 'INSERT')
		AND has_table_privilege(current_user, 'public.staff_sessions', 'UPDATE')
		AND NOT has_table_privilege(current_user, 'public.staff_sessions', 'DELETE')
		AND has_table_privilege(current_user, 'public.staff_mfa_recovery_codes', 'SELECT')
		AND has_table_privilege(current_user, 'public.staff_mfa_recovery_codes', 'INSERT')
		AND NOT has_table_privilege(current_user, 'public.staff_mfa_recovery_codes', 'UPDATE')
		AND has_table_privilege(current_user, 'public.staff_mfa_recovery_codes', 'DELETE')
		AND has_table_privilege(current_user, 'public.student_answer_options', 'SELECT')
		AND has_table_privilege(current_user, 'public.student_answer_options', 'INSERT')
		AND NOT has_table_privilege(current_user, 'public.student_answer_options', 'UPDATE')
		AND has_table_privilege(current_user, 'public.student_answer_options', 'DELETE')
		AND has_table_privilege(current_user, 'public.question_options', 'DELETE')
		AND has_table_privilege(current_user, 'public.question_criteria', 'DELETE')
		AND has_table_privilege(current_user, 'public.question_common_mistakes', 'DELETE')
		AND has_table_privilege(current_user, 'public.question_bible_passages', 'DELETE')
		AND has_table_privilege(current_user, 'public.bible_passages', 'DELETE')
		AND has_table_privilege(current_user, 'public.staff_mfa_challenges', 'DELETE')
		AND has_table_privilege(current_user, 'public.staff_telegram_link_tokens', 'DELETE')
		AND NOT EXISTS (
		    SELECT 1
		    FROM pg_class seq
		    JOIN pg_namespace n ON n.oid = seq.relnamespace
		    WHERE n.nspname = 'public'
		      AND seq.relkind = 'S'
		      AND has_sequence_privilege(current_user, seq.oid, 'SELECT')
		)
		AND NOT EXISTS (
		    SELECT 1
		    FROM pg_class c
		    JOIN pg_namespace n ON n.oid = c.relnamespace
		    WHERE n.nspname = 'public'
		      AND c.relkind IN ('r', 'p')
		      AND c.relname <> 'schema_migrations'
		      AND c.relname NOT IN (
		          'question_options', 'question_criteria', 'question_common_mistakes',
		          'question_bible_passages', 'bible_passages', 'student_answer_options',
		          'staff_mfa_challenges', 'staff_mfa_recovery_codes', 'staff_telegram_link_tokens',
		          'students', 'student_chat_modes', 'student_curator_assignments',
		          'course_enrollments', 'course_enrollment_lessons', 'lesson_enrollments',
		          'student_answers', 'answer_attempts', 'answer_attempt_options',
		          'answer_attempt_reviews', 'conversations', 'conversation_participants',
		          'conversation_messages', 'conversation_message_reads',
		          'conversation_message_deliveries', 'conversation_response_waits'
		      )
		      AND has_table_privilege(current_user, c.oid, 'DELETE')
		)
	`).Scan(&narrowACL); err != nil {
		t.Fatalf("inspect least-privilege application ACLs: %v", err)
	}
	if !narrowACL {
		var deleteTables, sequenceSelect []string
		tableRows, err := runtimePool.Query(ctx, `
			SELECT c.relname
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = 'public'
			  AND c.relkind IN ('r', 'p')
			  AND has_table_privilege(current_user, c.oid, 'DELETE')
			ORDER BY c.relname
		`)
		if err != nil {
			t.Fatalf("inspect runtime DELETE table list: %v", err)
		}
		for tableRows.Next() {
			var name string
			if err := tableRows.Scan(&name); err != nil {
				tableRows.Close()
				t.Fatalf("read runtime DELETE table list: %v", err)
			}
			deleteTables = append(deleteTables, name)
		}
		tableRows.Close()
		sequenceRows, err := runtimePool.Query(ctx, `
			SELECT s.relname
			FROM pg_class s
			JOIN pg_namespace n ON n.oid = s.relnamespace
			WHERE n.nspname = 'public'
			  AND s.relkind = 'S'
			  AND has_sequence_privilege(current_user, s.oid, 'SELECT')
			ORDER BY s.relname
		`)
		if err != nil {
			t.Fatalf("inspect runtime sequence SELECT list: %v", err)
		}
		for sequenceRows.Next() {
			var name string
			if err := sequenceRows.Scan(&name); err != nil {
				sequenceRows.Close()
				t.Fatalf("read runtime sequence SELECT list: %v", err)
			}
			sequenceSelect = append(sequenceSelect, name)
		}
		sequenceRows.Close()
		t.Fatalf("bible_runtime has an unexpected UPDATE/DELETE privilege or is missing an operation required by the application (DELETE tables=%v, sequence SELECT=%v)", deleteTables, sequenceSelect)
	}

	// New migration-created tables are private by default. A migration must
	// explicitly grant only the operations needed by the feature.
	tableName := fmt.Sprintf("runtime_acl_regression_%d", time.Now().UnixNano())
	qualifiedTable := "public." + tableName
	qualifiedSequence := "public." + tableName + "_id_seq"
	if _, err := migratorPool.Exec(ctx, fmt.Sprintf(`
		CREATE TABLE %s (
			id BIGSERIAL PRIMARY KEY,
			value TEXT NOT NULL
		)
	`, qualifiedTable)); err != nil {
		t.Fatalf("create ordinary table as bible_migrator: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := migratorPool.Exec(cleanupCtx, "DROP TABLE IF EXISTS "+qualifiedTable); err != nil {
			t.Errorf("drop ordinary role-regression table: %v", err)
		}
	})

	var futureTablePrivate bool
	if err := runtimePool.QueryRow(ctx, `
		SELECT
		    NOT has_table_privilege(current_user, $1::regclass, 'SELECT')
		AND NOT has_table_privilege(current_user, $1::regclass, 'INSERT')
		AND NOT has_table_privilege(current_user, $1::regclass, 'UPDATE')
		AND NOT has_table_privilege(current_user, $1::regclass, 'DELETE')
		AND NOT has_sequence_privilege(current_user, $2::regclass, 'USAGE')
	`, qualifiedTable, qualifiedSequence).Scan(&futureTablePrivate); err != nil {
		t.Fatalf("inspect default privileges on a future table: %v", err)
	}
	if !futureTablePrivate {
		t.Fatal("a new migration-created table inherited runtime privileges without an explicit GRANT")
	}

	// The migration can safely opt a new table into runtime access explicitly.
	if _, err := migratorPool.Exec(ctx, fmt.Sprintf(
		"GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE %s TO bible_runtime", qualifiedTable,
	)); err != nil {
		t.Fatalf("grant explicit runtime table privileges: %v", err)
	}
	if _, err := migratorPool.Exec(ctx, fmt.Sprintf(
		"GRANT USAGE ON SEQUENCE %s TO bible_runtime", qualifiedSequence,
	)); err != nil {
		t.Fatalf("grant explicit runtime sequence privilege: %v", err)
	}

	var ordinaryTableOwner string
	if err := adminPool.QueryRow(ctx, `
		SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid = $1::regclass
	`, qualifiedTable).Scan(&ordinaryTableOwner); err != nil {
		t.Fatalf("read ordinary table owner: %v", err)
	}
	if ordinaryTableOwner != "bible_migrator" {
		t.Fatalf("ordinary table owner = %q, want bible_migrator", ordinaryTableOwner)
	}

	var insertedID int64
	if err := runtimePool.QueryRow(ctx, "INSERT INTO "+qualifiedTable+" (value) VALUES ('before') RETURNING id").Scan(&insertedID); err != nil {
		t.Fatalf("runtime INSERT on explicitly granted table: %v", err)
	}
	if _, err := runtimePool.Exec(ctx, "UPDATE "+qualifiedTable+" SET value = 'after' WHERE id = $1", insertedID); err != nil {
		t.Fatalf("runtime UPDATE on explicitly granted table: %v", err)
	}
	var value string
	if err := runtimePool.QueryRow(ctx, "SELECT value FROM "+qualifiedTable+" WHERE id = $1", insertedID).Scan(&value); err != nil {
		t.Fatalf("runtime SELECT on explicitly granted table: %v", err)
	}
	if value != "after" {
		t.Fatalf("ordinary table value = %q, want after", value)
	}
	if _, err := runtimePool.Exec(ctx, "DELETE FROM "+qualifiedTable+" WHERE id = $1", insertedID); err != nil {
		t.Fatalf("runtime DELETE on explicitly granted table: %v", err)
	}
}
