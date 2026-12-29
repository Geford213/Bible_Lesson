package database

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// CheckUserReadiness validates the actual User schema and runtime privileges.
// It intentionally does not query or depend on Auth/Lessons-owned relations.
func CheckUserReadiness(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("User runtime PostgreSQL pool is nil")
	}

	required := []string{
		"students",
		"staff_profiles",
		"staff_authorization_projection",
		"student_curator_assignments",
		"staff_referral_codes",
		"staff_lesson_referral_codes",
		"staff_telegram_link_tokens",
		"staff_notification_preferences",
		"staff_event_notification_deliveries",
		"staff_audit_events",
		"audit_outbox",
		"conversations",
		"conversation_participants",
		"conversation_messages",
		"conversation_message_reads",
		"conversation_message_deliveries",
		"conversation_response_waits",
		"student_chat_modes",
		"telegram_update_receipts",
	}
	rows, err := pool.Query(ctx, `
		SELECT required.name, relation.oid IS NOT NULL
		FROM unnest($1::text[]) AS required(name)
		LEFT JOIN pg_catalog.pg_class relation
		  ON relation.relnamespace = pg_catalog.to_regnamespace('"user"')
		 AND relation.relname = required.name
		 AND relation.relkind = 'r'
		ORDER BY required.name
	`, required)
	if err != nil {
		return fmt.Errorf("inspect required User-owned relations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var exists bool
		if err := rows.Scan(&name, &exists); err != nil {
			return fmt.Errorf("scan User relation readiness: %w", err)
		}
		if !exists {
			return fmt.Errorf("required User relation user.%s is missing", name)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate User relation readiness: %w", err)
	}

	var currentUser, sessionUser, databaseName, schemaOwner string
	var bypassRLS, superuser, schemaCreate, authUsage, lessonsUsage bool
	if err := pool.QueryRow(ctx, `
		SELECT current_user,
		       session_user,
		       current_database(),
		       (SELECT pg_catalog.pg_get_userbyid(nspowner)
		          FROM pg_catalog.pg_namespace WHERE nspname = 'user'),
		       role.rolbypassrls,
		       role.rolsuper,
		       pg_catalog.has_schema_privilege(current_user, 'user', 'CREATE'),
		       pg_catalog.has_schema_privilege(current_user, 'auth', 'USAGE'),
		       pg_catalog.has_schema_privilege(current_user, 'lessons', 'USAGE')
		FROM pg_catalog.pg_roles role
		WHERE role.rolname = current_user
	`).Scan(&currentUser, &sessionUser, &databaseName, &schemaOwner,
		&bypassRLS, &superuser, &schemaCreate, &authUsage, &lessonsUsage); err != nil {
		return fmt.Errorf("inspect User role readiness: %w", err)
	}
	if currentUser != "user_runtime" || sessionUser != "user_runtime" ||
		databaseName == "" || schemaOwner != "user_owner" ||
		bypassRLS || superuser || schemaCreate || authUsage || lessonsUsage {
		return fmt.Errorf("User role/schema readiness invariant failed: role=%s session=%s database=%s owner=%s bypass=%t superuser=%t schema_create=%t auth_usage=%t lessons_usage=%t",
			currentUser, sessionUser, databaseName, schemaOwner, bypassRLS, superuser, schemaCreate, authUsage, lessonsUsage)
	}

	var missingRLS, missingForce int
	if err := pool.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE NOT relation.relrowsecurity),
			count(*) FILTER (WHERE expected.force_rls AND NOT relation.relforcerowsecurity)
		FROM (VALUES
			('students', true),
			('staff_profiles', true),
			('staff_authorization_projection', true),
			('student_curator_assignments', true),
			('staff_referral_codes', true),
			('staff_lesson_referral_codes', true),
			('staff_telegram_link_tokens', true),
			('staff_notification_preferences', true),
			('staff_event_notification_deliveries', true),
			('staff_audit_events', true),
			('audit_outbox', true),
			('conversations', true),
			('conversation_participants', true),
			('conversation_messages', true),
			('conversation_message_reads', true),
			('conversation_message_deliveries', true),
			('conversation_response_waits', true),
			('student_chat_modes', true),
			('telegram_update_receipts', false)
		) AS expected(name, force_rls)
		JOIN pg_catalog.pg_class relation
		  ON relation.relnamespace = pg_catalog.to_regnamespace('"user"')
		 AND relation.relname = expected.name
		 AND relation.relkind = 'r'
	`).Scan(&missingRLS, &missingForce); err != nil {
		return fmt.Errorf("inspect User row-level security readiness: %w", err)
	}
	if missingRLS != 0 || missingForce != 0 {
		return fmt.Errorf("User RLS readiness failed: disabled=%d not_forced=%d", missingRLS, missingForce)
	}

	var verifierExecute, receiptPrunerExecute, directAuthAccess, directLessonsAccess bool
	if err := pool.QueryRow(ctx, `
		SELECT
			pg_catalog.has_function_privilege(current_user,
				'platform.verify_rls_context(text,text,text,text,text,text)', 'EXECUTE'),
			pg_catalog.has_function_privilege(current_user,
				'"user".prune_telegram_update_receipts()', 'EXECUTE'),
			pg_catalog.has_schema_privilege(current_user, 'auth', 'USAGE'),
			pg_catalog.has_schema_privilege(current_user, 'lessons', 'USAGE')
	`).Scan(&verifierExecute, &receiptPrunerExecute, &directAuthAccess, &directLessonsAccess); err != nil {
		return fmt.Errorf("inspect User security function grants: %w", err)
	}
	if !verifierExecute || !receiptPrunerExecute || directAuthAccess || directLessonsAccess {
		return fmt.Errorf("User function/ownership grants are incomplete: verifier=%t receipt_pruner=%t auth=%t lessons=%t",
			verifierExecute, receiptPrunerExecute, directAuthAccess, directLessonsAccess)
	}
	return nil
}
