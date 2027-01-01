package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestUserPostgreSQLSchemaAndRLSIntegration(t *testing.T) {
	adminURL := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_ADMIN_DATABASE_URL"))
	runtimeURL := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_RUNTIME_DATABASE_URL"))
	keyPath := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_CONTEXT_KEY_FILE"))
	keyID := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_CONTEXT_KEY_ID"))
	actorKeyPath := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_ACTOR_CONTEXT_KEY_FILE"))
	actorKeyID := strings.TrimSpace(os.Getenv("USER_POSTGRES_TEST_ACTOR_CONTEXT_KEY_ID"))
	if adminURL == "" || runtimeURL == "" || keyPath == "" || keyID == "" ||
		actorKeyPath == "" || actorKeyID == "" {
		t.Skip("set User PostgreSQL admin/runtime DSNs and separate User and Auth actor test key files/IDs")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to isolated PostgreSQL admin database: %v", err)
	}
	defer admin.Close(context.Background())

	runtime, err := pgx.Connect(ctx, runtimeURL)
	if err != nil {
		t.Fatalf("connect as user_runtime: %v", err)
	}
	defer runtime.Close(context.Background())

	key, err := rlscontext.LoadKeyFile(keyPath)
	if err != nil {
		t.Fatalf("load test-only Platform RLS key: %v", err)
	}
	if len(keyID) != 16 || len(actorKeyID) != 16 {
		t.Fatalf("test User and Auth actor key IDs must contain 16 lowercase hex characters")
	}
	actorKey, err := rlscontext.LoadKeyFile(actorKeyPath)
	if err != nil {
		t.Fatalf("load test-only Auth actor RLS key: %v", err)
	}

	assertUserSchemaCatalog(t, ctx, admin)
	assertUserRuntimePrivileges(t, ctx, runtime)
	studentA, studentB, actorID := seedUserRLSFixtures(t, ctx, admin)
	assertStudentContextIsolation(t, ctx, runtime, key, keyID, studentA, studentB, actorID)
	assertUnsignedAndForgedContextDenied(t, ctx, runtime, studentA)
	assertStudentContextCRUD(t, ctx, runtime, key, keyID, studentA, studentB)
	assertUntrustedContextCRUDDenied(t, ctx, runtime, studentA, studentB)
	assertAdministratorRLSAccess(t, ctx, runtime, actorKey, actorKeyID, actorID+1, studentA, studentB)
	assertUserKeyCannotSignActorContext(t, ctx, runtime, key, keyID, actorID)
	assertActorContextAccess(t, ctx, runtime, actorKey, actorKeyID, key, keyID, actorID, studentA, studentB)
	assertCuratorStudentCRUD(t, ctx, runtime, actorKey, actorKeyID, actorID, studentA, studentB)
	assertStaffProfileIsolation(t, ctx, runtime, key, keyID, actorKey, actorKeyID, actorID, studentA)
	assertActorContextInvalidation(t, ctx, admin, runtime, actorKey, actorKeyID, actorID, studentA)
	assertUserSystemRoleRetired(t, ctx, admin)
	assertConversationForeignKeyConsistency(t, ctx, admin, studentA, studentB)
	assertTelegramReceiptIdempotency(t, ctx, admin)
}

func assertUserSchemaCatalog(t *testing.T, ctx context.Context, admin *pgx.Conn) {
	t.Helper()
	required := []string{
		"students", "staff_profiles", "staff_authorization_projection",
		"student_curator_assignments", "staff_referral_codes",
		"staff_lesson_referral_codes", "staff_telegram_link_tokens",
		"staff_notification_preferences", "staff_event_notification_deliveries",
		"staff_audit_events", "audit_outbox", "conversations",
		"conversation_participants", "conversation_messages",
		"conversation_message_reads", "conversation_message_deliveries",
		"conversation_response_waits", "student_chat_modes",
		"telegram_update_receipts",
	}
	for _, name := range required {
		var exists bool
		if err := admin.QueryRow(ctx, `
			SELECT pg_catalog.to_regclass(pg_catalog.format('%I.%I', 'user', $1::text)) IS NOT NULL
		`, name).Scan(&exists); err != nil {
			t.Fatalf("resolve User relation %s: %v", name, err)
		}
		if !exists {
			t.Errorf("User-owned relation user.%s is missing", name)
		}
	}

	var owner string
	if err := admin.QueryRow(ctx, `
		SELECT pg_catalog.pg_get_userbyid(nspowner)
		FROM pg_catalog.pg_namespace
		WHERE nspname = 'user'
	`).Scan(&owner); err != nil {
		t.Fatalf("read User schema owner: %v", err)
	}
	if owner != "user_owner" {
		t.Fatalf("User schema owner = %q, want user_owner", owner)
	}

	var wrongOwners int
	if err := admin.QueryRow(ctx, `
		SELECT count(*)
		FROM pg_catalog.pg_class relation
		JOIN pg_catalog.pg_namespace namespace ON namespace.oid = relation.relnamespace
		WHERE namespace.nspname = 'user'
		  AND relation.relkind IN ('r', 'v', 'S')
		  AND pg_catalog.pg_get_userbyid(relation.relowner) <> 'user_owner'
	`).Scan(&wrongOwners); err != nil {
		t.Fatalf("inspect User object owners: %v", err)
	}
	if wrongOwners != 0 {
		t.Errorf("%d User relations/sequences are not owned by user_owner", wrongOwners)
	}

	var disabledRLS, unforcedRLS int
	if err := admin.QueryRow(ctx, `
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
	`).Scan(&disabledRLS, &unforcedRLS); err != nil {
		t.Fatalf("inspect User RLS flags: %v", err)
	}
	if disabledRLS != 0 || unforcedRLS != 0 {
		t.Errorf("User RLS flags: disabled=%d, force-missing=%d", disabledRLS, unforcedRLS)
	}
}

func assertUserRuntimePrivileges(t *testing.T, ctx context.Context, runtime *pgx.Conn) {
	t.Helper()
	var role, sessionRole, schemaOwner string
	var bypassRLS, superuser, schemaCreate, authUsage, lessonsUsage bool
	if err := runtime.QueryRow(ctx, `
		SELECT current_user,
		       session_user,
		       role.rolbypassrls,
		       role.rolsuper,
		       pg_catalog.pg_get_userbyid(namespace.nspowner),
		       pg_catalog.has_schema_privilege(current_user, 'user', 'CREATE'),
		       pg_catalog.has_schema_privilege(current_user, 'auth', 'USAGE'),
		       pg_catalog.has_schema_privilege(current_user, 'lessons', 'USAGE')
		FROM pg_catalog.pg_roles role
		CROSS JOIN pg_catalog.pg_namespace namespace
		WHERE role.rolname = current_user
		  AND namespace.nspname = 'user'
	`).Scan(&role, &sessionRole, &bypassRLS, &superuser, &schemaOwner,
		&schemaCreate, &authUsage, &lessonsUsage); err != nil {
		t.Fatalf("inspect user_runtime role identity: %v", err)
	}
	if role != "user_runtime" || sessionRole != "user_runtime" ||
		bypassRLS || superuser || schemaOwner != "user_owner" ||
		schemaCreate || authUsage || lessonsUsage {
		t.Fatalf("unsafe User runtime privileges: role=%s session=%s bypass=%t superuser=%t owner=%s create=%t auth=%t lessons=%t",
			role, sessionRole, bypassRLS, superuser, schemaOwner, schemaCreate, authUsage, lessonsUsage)
	}

	var canReadKeys, canReadCentralAudit, canReadAuth bool
	if err := runtime.QueryRow(ctx, `
		SELECT
			pg_catalog.has_table_privilege(current_user, 'platform.security_context_keys', 'SELECT'),
			pg_catalog.has_table_privilege(current_user, 'platform.audit_events', 'SELECT'),
			pg_catalog.has_schema_privilege(current_user, 'auth', 'USAGE')
	`).Scan(&canReadKeys, &canReadCentralAudit, &canReadAuth); err != nil {
		t.Fatalf("inspect cross-service privileges: %v", err)
	}
	if canReadKeys || canReadCentralAudit || canReadAuth {
		t.Errorf("User runtime has forbidden cross-service access: keys=%t central_audit=%t auth=%t",
			canReadKeys, canReadCentralAudit, canReadAuth)
	}

	var verifierExecute, actorScopeExecute, studentScopeExecute bool
	if err := runtime.QueryRow(ctx, `
		SELECT
			pg_catalog.has_function_privilege(
				current_user,
				'platform.verify_rls_context(text,text,text,text,text,text)',
				'EXECUTE'
			),
			pg_catalog.has_function_privilege(current_user, '"user".is_active_staff_actor(text)', 'EXECUTE'),
			pg_catalog.has_function_privilege(current_user, '"user".can_access_student(bigint)', 'EXECUTE')
	`).Scan(&verifierExecute, &actorScopeExecute, &studentScopeExecute); err != nil {
		t.Fatalf("inspect RLS verifier/scope grants: %v", err)
	}
	if !verifierExecute || !actorScopeExecute || !studentScopeExecute {
		t.Errorf("user_runtime helper function grants incomplete: verifier=%t actor_scope=%t student_scope=%t",
			verifierExecute, actorScopeExecute, studentScopeExecute)
	}
}

func seedUserRLSFixtures(t *testing.T, ctx context.Context, admin *pgx.Conn) (studentA, studentB, actorID int64) {
	t.Helper()
	studentA, studentB, actorID = 880001, 880002, 990001
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".students (id, telegram_id, display_name)
		VALUES ($1, 770001, 'PostgreSQL RLS Student A'),
		       ($2, 770002, 'PostgreSQL RLS Student B')
		ON CONFLICT (id) DO NOTHING
	`, studentA, studentB); err != nil {
		t.Fatalf("seed User student fixtures: %v", err)
	}
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".staff_profiles (staff_id, display_name, business_status, provisioning_state)
		VALUES ($1, 'PostgreSQL RLS Curator', 'active', 'active'),
		       ($2, 'PostgreSQL RLS Administrator', 'active', 'active'),
		       ($3, 'PostgreSQL RLS Projection Insert Target', 'active', 'active')
		ON CONFLICT (staff_id) DO NOTHING
	`, actorID, actorID+1, actorID+2); err != nil {
		t.Fatalf("seed User staff profile fixture: %v", err)
	}
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".staff_authorization_projection (
			staff_id, auth_status, role_codes, authorization_revision, login_email
		)
		VALUES ($1, 'active', ARRAY['curator']::text[], 1, 'rls-test@example.invalid'),
		       ($2, 'active', ARRAY['administrator']::text[], 1, 'admin-rls-test@example.invalid')
		ON CONFLICT (staff_id) DO UPDATE
		SET auth_status = EXCLUDED.auth_status,
		    role_codes = EXCLUDED.role_codes,
		    authorization_revision = EXCLUDED.authorization_revision,
		    login_email = EXCLUDED.login_email
	`, actorID, actorID+1); err != nil {
		t.Fatalf("seed User Auth projection fixture: %v", err)
	}
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".student_curator_assignments (student_id, curator_staff_id, status)
		VALUES ($1, $2, 'active')
		ON CONFLICT DO NOTHING
	`, studentA, actorID); err != nil {
		t.Fatalf("seed User curator assignment fixture: %v", err)
	}
	return studentA, studentB, actorID
}

func signAuthActorTestContext(t *testing.T, ctx context.Context, tx pgx.Tx, key []byte, keyID string, actorID string, revision int64) string {
	t.Helper()
	var transactionID int64
	var backendPID int32
	if err := tx.QueryRow(ctx, "SELECT pg_catalog.txid_current(), pg_catalog.pg_backend_pid()").Scan(&transactionID, &backendPID); err != nil {
		t.Fatalf("read actor transaction identity: %v", err)
	}
	nonce, err := rlscontext.NewNonce()
	if err != nil {
		t.Fatalf("create Auth actor test nonce: %v", err)
	}
	now := time.Now().UTC()
	token, err := rlscontext.Sign(rlscontext.Claims{
		KeyID: keyID,
		Issuer: "auth",
		Caller: "auth-service",
		Audience: "user",
		Schema: "user",
		Resource: "user_data",
		Action: "access",
		Type: rlscontext.ActorContext,
		ActorStaffID: actorID,
		AuthorizationRevision: revision,
		RequestID: "auth-postgres-integration",
		CorrelationID: "auth-postgres-integration",
		TransactionID: transactionID,
		BackendPID: backendPID,
		Nonce: nonce,
		IssuedAt: now,
		ExpiresAt: now.Add(60 * time.Second),
	}, key)
	if err != nil {
		t.Fatalf("sign Auth actor test context: %v", err)
	}
	return token
}

func assertUserKeyCannotSignActorContext(t *testing.T, ctx context.Context, runtime *pgx.Conn, userKey []byte, userKeyID string, actorID int64) {
	t.Helper()
	tx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin User-key actor forgery test: %v", err)
	}
	token := signUserTestContext(t, ctx, tx, userKey, userKeyID, rlscontext.ActorContext, "", fmt.Sprint(actorID), 1)
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("install User-key forged actor context: %v", err)
	}
	var visible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_profiles WHERE staff_id = $1`, actorID).Scan(&visible); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read protected staff profile with User-signed actor: %v", err)
	}
	if visible != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("User context key exposed %d Auth actor profile rows; expected fail-closed", visible)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit User-key actor forgery test: %v", err)
	}
}

func signUserTestContext(t *testing.T, ctx context.Context, tx pgx.Tx, key []byte, keyID string, contextType rlscontext.ContextType, subjectID, actorID string, revision int64) string {
	t.Helper()
	var transactionID int64
	var backendPID int32
	if err := tx.QueryRow(ctx, "SELECT pg_catalog.txid_current(), pg_catalog.pg_backend_pid()").Scan(&transactionID, &backendPID); err != nil {
		t.Fatalf("read test transaction identity: %v", err)
	}
	nonce, err := rlscontext.NewNonce()
	if err != nil {
		t.Fatalf("create test RLS nonce: %v", err)
	}
	now := time.Now().UTC()
	token, err := rlscontext.Sign(rlscontext.Claims{
		KeyID: keyID,
		Issuer: map[rlscontext.ContextType]string{
			rlscontext.StudentContext: "user",
			rlscontext.ActorContext: "auth",
			rlscontext.ServiceContext: "user",
		}[contextType],
		Caller: "user-service",
		Audience: "user",
		Schema: "user",
		Resource: "user_data",
		Action: "access",
		Type: contextType,
		SubjectID: subjectID,
		ActorStaffID: actorID,
		AuthorizationRevision: revision,
		RequestID: "user-postgres-integration",
		CorrelationID: "user-postgres-integration",
		TransactionID: transactionID,
		BackendPID: backendPID,
		Nonce: nonce,
		IssuedAt: now,
		ExpiresAt: now.Add(90 * time.Second),
	}, key)
	if err != nil {
		t.Fatalf("sign test RLS context: %v", err)
	}
	return token
}

func assertStudentContextIsolation(t *testing.T, ctx context.Context, runtime *pgx.Conn, key []byte, keyID string, studentA, studentB, actorID int64) {
	t.Helper()
	tx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin Student RLS test transaction: %v", err)
	}
	token := signUserTestContext(t, ctx, tx, key, keyID, rlscontext.StudentContext, fmt.Sprint(studentA), "", 0)
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("set signed Student context: %v", err)
	}
	rows, err := tx.Query(ctx, `SELECT id FROM "user".students ORDER BY id`)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("select students under signed Student context: %v", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			_ = tx.Rollback(ctx)
			t.Fatalf("scan Student RLS result: %v", err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("iterate Student RLS result: %v", err)
	}
	if len(ids) != 1 || ids[0] != studentA {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student RLS returned %v, want only [%d] (must exclude %d)", ids, studentA, studentB)
	}
	var studentProjectionRows int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_authorization_projection WHERE staff_id IN ($1, $2)`, actorID, actorID+1).Scan(&studentProjectionRows); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read staff projection under student context (must not recurse): %v", err)
	}
	if studentProjectionRows != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("student context exposed %d Auth projection rows, want 0", studentProjectionRows)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit Student RLS test transaction: %v", err)
	}
	var leaked string
	if err := runtime.QueryRow(ctx, "SELECT COALESCE(pg_catalog.current_setting('app.rls_context', true), '')").Scan(&leaked); err != nil {
		t.Fatalf("read transaction-local RLS context after commit: %v", err)
	}
	if leaked != "" {
		t.Fatalf("transaction-local RLS context leaked after COMMIT: %q", leaked)
	}
}

func assertUnsignedAndForgedContextDenied(t *testing.T, ctx context.Context, runtime *pgx.Conn, studentID int64) {
	t.Helper()
	for _, test := range []struct {
		name, setting, value string
	}{
		{name: "unsigned legacy student GUC", setting: "app.rls_student_id", value: fmt.Sprint(studentID)},
		{name: "forged signed context", setting: "app.rls_context", value: "unsigned-or-forged-token"},
	} {
		tx, err := runtime.Begin(ctx)
		if err != nil {
			t.Fatalf("%s: begin transaction: %v", test.name, err)
		}
		if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config($1, $2, true)", test.setting, test.value); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("%s: set untrusted context: %v", test.name, err)
		}
		var visible int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, studentID).Scan(&visible); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("%s: query under invalid context: %v", test.name, err)
		}
		if visible != 0 {
			_ = tx.Rollback(ctx)
			t.Errorf("%s unexpectedly exposed %d student rows", test.name, visible)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("%s: commit: %v", test.name, err)
		}
	}
}

func assertStudentContextCRUD(t *testing.T, ctx context.Context, runtime *pgx.Conn, key []byte, keyID string, studentA, studentB int64) {
	t.Helper()
	tx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin Student CRUD transaction: %v", err)
	}
	token := signUserTestContext(t, ctx, tx, key, keyID, rlscontext.StudentContext, fmt.Sprint(studentA), "", 0)
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("set Student CRUD context: %v", err)
	}

	var ownRows, foreignRows int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, studentA).Scan(&ownRows); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student SELECT own row: %v", err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, studentB).Scan(&foreignRows); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student SELECT foreign row: %v", err)
	}
	if ownRows != 1 || foreignRows != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student SELECT scope: own=%d foreign=%d", ownRows, foreignRows)
	}

	tag, err := tx.Exec(ctx, `UPDATE "user".students SET display_name = 'Student RLS own update' WHERE id = $1`, studentA)
	if err != nil || tag.RowsAffected() != 1 {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student UPDATE own row: rows=%d err=%v", tag.RowsAffected(), err)
	}
	tag, err = tx.Exec(ctx, `UPDATE "user".students SET display_name = 'forbidden foreign update' WHERE id = $1`, studentB)
	if err != nil || tag.RowsAffected() != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student UPDATE foreign row should affect zero rows: rows=%d err=%v", tag.RowsAffected(), err)
	}
	tag, err = tx.Exec(ctx, `DELETE FROM "user".students WHERE id = $1`, studentB)
	if err != nil || tag.RowsAffected() != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student DELETE foreign row should affect zero rows: rows=%d err=%v", tag.RowsAffected(), err)
	}
	tag, err = tx.Exec(ctx, `DELETE FROM "user".students WHERE id = $1`, studentA)
	if err != nil || tag.RowsAffected() != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student DELETE own row must be denied: rows=%d err=%v", tag.RowsAffected(), err)
	}
	var ownRowsAfterDelete int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, studentA).Scan(&ownRowsAfterDelete); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("verify Student DELETE did not remove own row: %v", err)
	}
	if ownRowsAfterDelete != 1 {
		_ = tx.Rollback(ctx)
		t.Fatalf("Student DELETE removed own protected row, remaining rows=%d want 1", ownRowsAfterDelete)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback Student CRUD fixture changes: %v", err)
	}

	// A Student may not create or mutate another student's identity, even with
	// a correctly signed context. Use a distinct key so a duplicate PK cannot
	// be the reason this INSERT fails.
	insertTx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin Student INSERT denial test: %v", err)
	}
	insertToken := signUserTestContext(t, ctx, insertTx, key, keyID, rlscontext.StudentContext, fmt.Sprint(studentA), "", 0)
	if _, err := insertTx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", insertToken); err != nil {
		_ = insertTx.Rollback(ctx)
		t.Fatalf("set Student INSERT denial context: %v", err)
	}
	if _, err := insertTx.Exec(ctx, `
		INSERT INTO "user".students (id, telegram_id, display_name)
		VALUES ($1, $2, 'forbidden foreign student')
	`, studentB+1000, 779999); err == nil {
		_ = insertTx.Rollback(ctx)
		t.Fatal("Student context inserted a row outside its subject scope")
	}
	_ = insertTx.Rollback(ctx)
}

func assertUntrustedContextCRUDDenied(t *testing.T, ctx context.Context, runtime *pgx.Conn, studentA, studentB int64) {
	t.Helper()
	cases := []struct {
		name string
		setting string
		value string
	}{
		{name: "missing context"},
		{name: "unsigned legacy GUC", setting: "app.rls_student_id", value: fmt.Sprint(studentA)},
		{name: "forged signed context", setting: "app.rls_context", value: "unsigned-or-forged-token"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			tx, err := runtime.Begin(ctx)
			if err != nil {
				t.Fatalf("begin untrusted CRUD transaction: %v", err)
			}
			if test.setting != "" {
				if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config($1, $2, true)", test.setting, test.value); err != nil {
					_ = tx.Rollback(ctx)
					t.Fatalf("set untrusted RLS value: %v", err)
				}
			}
			var visible int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, studentA).Scan(&visible); err != nil {
				_ = tx.Rollback(ctx)
				t.Fatalf("untrusted SELECT: %v", err)
			}
			if visible != 0 {
				_ = tx.Rollback(ctx)
				t.Fatalf("untrusted SELECT exposed %d rows", visible)
			}
			tag, err := tx.Exec(ctx, `UPDATE "user".students SET display_name = 'forbidden update' WHERE id = $1`, studentA)
			if err != nil || tag.RowsAffected() != 0 {
				_ = tx.Rollback(ctx)
				t.Fatalf("untrusted UPDATE should affect zero rows: rows=%d err=%v", tag.RowsAffected(), err)
			}
			tag, err = tx.Exec(ctx, `DELETE FROM "user".students WHERE id = $1`, studentA)
			if err != nil || tag.RowsAffected() != 0 {
				_ = tx.Rollback(ctx)
				t.Fatalf("untrusted DELETE should affect zero rows: rows=%d err=%v", tag.RowsAffected(), err)
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO "user".students (id, telegram_id, display_name)
				VALUES ($1, $2, 'forbidden untrusted student')
			`, studentB+2000, 779998); err == nil {
				_ = tx.Rollback(ctx)
				t.Fatal("untrusted context inserted a protected student row")
			}
			_ = tx.Rollback(ctx)
		})
	}
}

func assertAdministratorRLSAccess(t *testing.T, ctx context.Context, runtime *pgx.Conn, actorKey []byte, actorKeyID string, adminID, studentA, studentB int64) {
	t.Helper()
	tx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin administrator RLS transaction: %v", err)
	}
	token := signAuthActorTestContext(t, ctx, tx, actorKey, actorKeyID, fmt.Sprint(adminID), 1)
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("set Auth administrator context: %v", err)
	}
	var visible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = ANY($1::bigint[])`, []int64{studentA, studentB}).Scan(&visible); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("administrator SELECT all students: %v", err)
	}
	if visible != 2 {
		_ = tx.Rollback(ctx)
		t.Fatalf("administrator saw %d students, want 2", visible)
	}
	var staffProfilesVisible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_profiles`).Scan(&staffProfilesVisible); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("administrator SELECT staff directory: %v", err)
	}
	if staffProfilesVisible < 3 {
		_ = tx.Rollback(ctx)
		t.Fatalf("administrator saw %d staff profiles, want the complete directory fixture", staffProfilesVisible)
	}
	tag, err := tx.Exec(ctx, `UPDATE "user".students SET display_name = 'administrator update' WHERE id = $1`, studentB)
	if err != nil || tag.RowsAffected() != 1 {
		_ = tx.Rollback(ctx)
		t.Fatalf("administrator UPDATE: rows=%d err=%v", tag.RowsAffected(), err)
	}
	insertID := studentB + 3000
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".students (id, telegram_id, display_name)
		VALUES ($1, $2, 'administrator insert')
	`, insertID, 779997); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("administrator INSERT: %v", err)
	}
	tag, err = tx.Exec(ctx, `DELETE FROM "user".students WHERE id = $1`, insertID)
	if err != nil || tag.RowsAffected() != 1 {
		_ = tx.Rollback(ctx)
		t.Fatalf("administrator DELETE: rows=%d err=%v", tag.RowsAffected(), err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback administrator RLS fixture changes: %v", err)
	}
}

func assertActorContextAccess(t *testing.T, ctx context.Context, runtime *pgx.Conn, actorKey []byte, actorKeyID string, serviceKey []byte, serviceKeyID string, actorID, assignedStudentID, foreignStudentID int64) {
	t.Helper()
	tx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin actor context transaction: %v", err)
	}
	token := signAuthActorTestContext(t, ctx, tx, actorKey, actorKeyID, fmt.Sprint(actorID), 1)
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("set signed Auth actor context: %v", err)
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_profiles WHERE staff_id = $1`, actorID).Scan(&count); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read staff profile under Auth actor context: %v", err)
	}
	if count != 1 {
		_ = tx.Rollback(ctx)
		t.Fatalf("Auth actor context exposed %d own staff profiles, want 1", count)
	}
	var foreignProfileRows int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_profiles WHERE staff_id = $1`, actorID+1).Scan(&foreignProfileRows); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read another staff profile under curator actor context: %v", err)
	}
	if foreignProfileRows != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator actor exposed %d unrelated staff profiles", foreignProfileRows)
	}
	// Check the complete relation, not only the administrator fixture above.
	// Curators must never receive directory visibility through a correlated
	// predicate that accidentally binds the target staff_id to the projection.
	var allForeignProfileRows int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_profiles WHERE staff_id <> $1`, actorID).Scan(&allForeignProfileRows); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("count unrelated staff profiles under curator actor context: %v", err)
	}
	if allForeignProfileRows != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator actor exposed %d total unrelated staff profiles, want 0", allForeignProfileRows)
	}
	var actorProjectionRows int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_authorization_projection WHERE staff_id IN ($1, $2)`, actorID, actorID+1).Scan(&actorProjectionRows); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read Auth projection under actor context: %v", err)
	}
	if actorProjectionRows != 1 {
		_ = tx.Rollback(ctx)
		t.Fatalf("Auth actor context saw %d projection rows, want only its own row", actorProjectionRows)
	}

	var assignedVisible, foreignVisible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, assignedStudentID).Scan(&assignedVisible); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read assigned student under curator actor context: %v", err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, foreignStudentID).Scan(&foreignVisible); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read unassigned student under curator actor context: %v", err)
	}
	if assignedVisible != 1 || foreignVisible != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator RLS isolation failed: assigned=%d foreign=%d, want assigned=1 foreign=0",
			assignedVisible, foreignVisible)
	}
	var assignmentsVisible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".student_curator_assignments`).Scan(&assignmentsVisible); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read curator assignment projection under actor context: %v", err)
	}
	if assignmentsVisible != 1 {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator actor saw %d assignment rows, want only own active assignment", assignmentsVisible)
	}
	if tag, err := tx.Exec(ctx, `
		UPDATE "user".staff_authorization_projection
		SET role_codes = ARRAY['administrator']::text[]
		WHERE staff_id = $1
	`, actorID); err == nil && tag.RowsAffected() != 0 {
		_ = tx.Rollback(ctx)
		t.Fatal("Auth actor context mutated its own authorization projection")
	}
	// A rejected INSERT aborts the current PostgreSQL transaction. Isolate
	// the expected RLS violation so the subsequent read-only transaction can
	// still commit successfully.
	if _, err := tx.Exec(ctx, `SAVEPOINT actor_projection_insert_denial`); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("create projection-insert denial savepoint: %v", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".staff_authorization_projection (
			staff_id, auth_status, role_codes, authorization_revision, observed_at, updated_at
		)
		VALUES ($1, 'active', ARRAY['curator']::text[], 1, clock_timestamp(), clock_timestamp())
	`, actorID+2); err == nil {
		_ = tx.Rollback(ctx)
		t.Fatal("Auth actor context can insert an Auth authorization projection")
	}
	if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT actor_projection_insert_denial`); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("recover from expected projection-insert RLS denial: %v", err)
	}
	if _, err := tx.Exec(ctx, `RELEASE SAVEPOINT actor_projection_insert_denial`); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("release projection-insert denial savepoint: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit Auth actor context transaction: %v", err)
	}

	serviceTx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin signed service context transaction: %v", err)
	}
	serviceToken := signUserTestContext(t, ctx, serviceTx, serviceKey, serviceKeyID, rlscontext.ServiceContext, "", "", 0)
	if _, err := serviceTx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", serviceToken); err != nil {
		_ = serviceTx.Rollback(ctx)
		t.Fatalf("set signed service context: %v", err)
	}
	var serviceProjectionRows int
	if err := serviceTx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_authorization_projection WHERE staff_id IN ($1, $2)`, actorID, actorID+1).Scan(&serviceProjectionRows); err != nil {
		_ = serviceTx.Rollback(ctx)
		t.Fatalf("read Auth projections under service context: %v", err)
	}
	if serviceProjectionRows != 2 {
		_ = serviceTx.Rollback(ctx)
		t.Fatalf("service context saw %d Auth projection rows, want 2", serviceProjectionRows)
	}
	tag, err := serviceTx.Exec(ctx, `
		UPDATE "user".staff_authorization_projection
		SET observed_at = clock_timestamp()
		WHERE staff_id = $1
	`, actorID+1)
	if err != nil {
		_ = serviceTx.Rollback(ctx)
		t.Fatalf("signed service context could not update Auth projection: %v", err)
	}
	if tag.RowsAffected() != 1 {
		_ = serviceTx.Rollback(ctx)
		t.Fatalf("signed service context updated %d projection rows, want 1", tag.RowsAffected())
	}
	if err := serviceTx.Commit(ctx); err != nil {
		t.Fatalf("commit signed service context transaction: %v", err)
	}
}

func assertCuratorStudentCRUD(t *testing.T, ctx context.Context, runtime *pgx.Conn, actorKey []byte, actorKeyID string, curatorID, assignedStudentID, foreignStudentID int64) {
	t.Helper()
	tx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin curator Student CRUD transaction: %v", err)
	}
	token := signAuthActorTestContext(t, ctx, tx, actorKey, actorKeyID, fmt.Sprint(curatorID), 1)
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("set curator CRUD context: %v", err)
	}
	var assignedVisible, foreignVisible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, assignedStudentID).Scan(&assignedVisible); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator SELECT assigned Student: %v", err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, foreignStudentID).Scan(&foreignVisible); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator SELECT foreign Student: %v", err)
	}
	if assignedVisible != 1 || foreignVisible != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator SELECT scope assigned=%d foreign=%d", assignedVisible, foreignVisible)
	}
	tag, err := tx.Exec(ctx, `UPDATE "user".students SET display_name = 'curator assigned Student update' WHERE id = $1`, assignedStudentID)
	if err != nil || tag.RowsAffected() != 1 {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator UPDATE assigned Student: rows=%d err=%v", tag.RowsAffected(), err)
	}
	tag, err = tx.Exec(ctx, `UPDATE "user".students SET display_name = 'forbidden curator foreign update' WHERE id = $1`, foreignStudentID)
	if err != nil || tag.RowsAffected() != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator UPDATE foreign Student should affect zero rows: rows=%d err=%v", tag.RowsAffected(), err)
	}
	tag, err = tx.Exec(ctx, `DELETE FROM "user".students WHERE id = $1`, assignedStudentID)
	if err != nil || tag.RowsAffected() != 0 {
		_ = tx.Rollback(ctx)
		t.Fatalf("curator DELETE assigned Student must be denied: rows=%d err=%v", tag.RowsAffected(), err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".students (id, telegram_id, display_name)
		VALUES ($1, $2, 'forbidden curator Student insert')
	`, foreignStudentID+4000, 779996); err == nil {
		_ = tx.Rollback(ctx)
		t.Fatal("curator INSERT Student was accepted")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback curator Student CRUD fixture changes: %v", err)
	}
}

func assertStaffProfileIsolation(t *testing.T, ctx context.Context, runtime *pgx.Conn, userKey []byte, userKeyID string, actorKey []byte, actorKeyID string, curatorID, assignedStudentID int64) {
	t.Helper()
	studentTx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin Student assigned staff-profile test: %v", err)
	}
	studentToken := signUserTestContext(t, ctx, studentTx, userKey, userKeyID, rlscontext.StudentContext, fmt.Sprint(assignedStudentID), "", 0)
	if _, err := studentTx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", studentToken); err != nil {
		_ = studentTx.Rollback(ctx)
		t.Fatalf("set Student assigned-profile context: %v", err)
	}
	var assignedProfiles int
	if err := studentTx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_profiles WHERE staff_id = $1`, curatorID).Scan(&assignedProfiles); err != nil {
		_ = studentTx.Rollback(ctx)
		t.Fatalf("Student SELECT assigned curator profile: %v", err)
	}
	if assignedProfiles != 1 {
		_ = studentTx.Rollback(ctx)
		t.Fatalf("Student saw %d assigned curator profiles, want 1", assignedProfiles)
	}
	var unassignedProfiles int
	if err := studentTx.QueryRow(ctx, `SELECT count(*) FROM "user".staff_profiles WHERE staff_id = $1`, curatorID+1).Scan(&unassignedProfiles); err != nil {
		_ = studentTx.Rollback(ctx)
		t.Fatalf("Student SELECT unassigned staff profile: %v", err)
	}
	if unassignedProfiles != 0 {
		_ = studentTx.Rollback(ctx)
		t.Fatalf("Student saw %d unassigned staff profiles", unassignedProfiles)
	}
	_ = studentTx.Rollback(ctx)

	curatorTx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatalf("begin curator staff-profile test: %v", err)
	}
	curatorToken := signAuthActorTestContext(t, ctx, curatorTx, actorKey, actorKeyID, fmt.Sprint(curatorID), 1)
	if _, err := curatorTx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", curatorToken); err != nil {
		_ = curatorTx.Rollback(ctx)
		t.Fatalf("set curator staff-profile context: %v", err)
	}
	tag, err := curatorTx.Exec(ctx, `UPDATE "user".staff_profiles SET display_name = 'forbidden curator profile edit' WHERE staff_id = $1`, curatorID+1)
	if err != nil || tag.RowsAffected() != 0 {
		_ = curatorTx.Rollback(ctx)
		t.Fatalf("curator UPDATE another staff profile must be denied: rows=%d err=%v", tag.RowsAffected(), err)
	}
	// user_runtime intentionally has no general DELETE grant on staff_profiles.
	// If a grant is added later, the operation must still be filtered by RLS.
	tag, err = curatorTx.Exec(ctx, `DELETE FROM "user".staff_profiles WHERE staff_id = $1`, curatorID+1)
	if err != nil {
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" || !strings.Contains(pgErr.Message, "staff_profiles") {
			_ = curatorTx.Rollback(ctx)
			t.Fatalf("curator DELETE another staff profile returned unexpected error: %v", err)
		}
	} else if tag.RowsAffected() != 0 {
		_ = curatorTx.Rollback(ctx)
		t.Fatalf("curator DELETE another staff profile affected %d rows, want 0", tag.RowsAffected())
	}
	_ = curatorTx.Rollback(ctx)
}

func assertActorContextInvalidation(t *testing.T, ctx context.Context, admin, runtime *pgx.Conn, actorKey []byte, actorKeyID string, actorID, studentID int64) {
	t.Helper()
	assertActorRows := func(name string, revision int64, want int) {
		t.Helper()
		tx, err := runtime.Begin(ctx)
		if err != nil {
			t.Fatalf("%s: begin actor invalidation test: %v", name, err)
		}
		token := signAuthActorTestContext(t, ctx, tx, actorKey, actorKeyID, fmt.Sprint(actorID), revision)
		if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', $1, true)", token); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("%s: set actor context: %v", name, err)
		}
		var visible int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM "user".students WHERE id = $1`, studentID).Scan(&visible); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("%s: query protected student: %v", name, err)
		}
		if visible != want {
			_ = tx.Rollback(ctx)
			t.Fatalf("%s: actor saw %d student rows, want %d", name, visible, want)
		}
		_ = tx.Rollback(ctx)
	}

	// A signed token carrying an older Auth authorization revision must not
	// continue to expose rows after the local projection has advanced.
	if _, err := admin.Exec(ctx, `
		UPDATE "user".staff_authorization_projection
		SET authorization_revision = 2
		WHERE staff_id = $1
	`, actorID); err != nil {
		t.Fatalf("advance authorization projection revision: %v", err)
	}
	assertActorRows("stale authorization revision", 1, 0)

	// A matching revision is still insufficient after the curator role is
	// revoked in the authorization projection.
	if _, err := admin.Exec(ctx, `
		UPDATE "user".staff_authorization_projection
		SET authorization_revision = 3, role_codes = ARRAY[]::text[]
		WHERE staff_id = $1
	`, actorID); err != nil {
		t.Fatalf("revoke curator role in authorization projection: %v", err)
	}
	assertActorRows("revoked curator role", 3, 0)

	// A current, correctly signed actor token is denied when the User staff
	// profile is suspended, even when the Auth projection still lists curator.
	if _, err := admin.Exec(ctx, `
		UPDATE "user".staff_authorization_projection
		SET authorization_revision = 4, role_codes = ARRAY['curator']::text[]
		WHERE staff_id = $1
	`, actorID); err != nil {
		t.Fatalf("restore curator role in projection: %v", err)
	}
	if _, err := admin.Exec(ctx, `
		UPDATE "user".staff_profiles SET business_status = 'suspended' WHERE staff_id = $1
	`, actorID); err != nil {
		t.Fatalf("suspend curator profile: %v", err)
	}
	assertActorRows("inactive staff profile", 4, 0)

	// Restore fixture state for any remaining test cases.
	if _, err := admin.Exec(ctx, `
		UPDATE "user".staff_profiles SET business_status = 'active' WHERE staff_id = $1
	`, actorID); err != nil {
		t.Fatalf("restore actor profile state: %v", err)
	}
	if _, err := admin.Exec(ctx, `
		UPDATE "user".staff_authorization_projection
		SET authorization_revision = 5, role_codes = ARRAY['curator']::text[]
		WHERE staff_id = $1
	`, actorID); err != nil {
		t.Fatalf("restore actor projection state: %v", err)
	}
}

func assertUserSystemRoleRetired(t *testing.T, ctx context.Context, admin *pgx.Conn) {
	t.Helper()
	var systemLogin, systemSuperuser, systemBypass, systemConnect, userSchemaUsage, platformSchemaUsage bool
	if err := admin.QueryRow(ctx, `
		SELECT role.rolcanlogin,
		       role.rolsuper,
		       role.rolbypassrls,
		       pg_catalog.has_database_privilege('user_system', current_database(), 'CONNECT'),
		       pg_catalog.has_schema_privilege('user_system', 'user', 'USAGE'),
		       pg_catalog.has_schema_privilege('user_system', 'platform', 'USAGE')
		FROM pg_catalog.pg_roles role
		WHERE role.rolname = 'user_system'
	`).Scan(&systemLogin, &systemSuperuser, &systemBypass, &systemConnect, &userSchemaUsage, &platformSchemaUsage); err != nil {
		t.Fatalf("inspect retired User system role: %v", err)
	}
	if systemLogin || systemSuperuser || systemBypass || systemConnect || userSchemaUsage || platformSchemaUsage {
		t.Fatalf("User system role remains privileged: login=%t superuser=%t bypass=%t connect=%t user_schema=%t platform_schema=%t",
			systemLogin, systemSuperuser, systemBypass, systemConnect, userSchemaUsage, platformSchemaUsage)
	}
	var lessonsLogin, lessonsBypass, lessonsSchemaUsage bool
	if err := admin.QueryRow(ctx, `
		SELECT role.rolcanlogin,
		       role.rolbypassrls,
		       pg_catalog.has_schema_privilege('lessons_system', 'lessons', 'USAGE')
		FROM pg_catalog.pg_roles role
		WHERE role.rolname = 'lessons_system'
	`).Scan(&lessonsLogin, &lessonsBypass, &lessonsSchemaUsage); err != nil {
		t.Fatalf("inspect active Lessons system role: %v", err)
	}
	if !lessonsLogin || !lessonsBypass || !lessonsSchemaUsage {
		t.Fatalf("Lessons system role was incorrectly removed: login=%t bypass=%t lessons_schema=%t",
			lessonsLogin, lessonsBypass, lessonsSchemaUsage)
	}
}

func assertConversationForeignKeyConsistency(t *testing.T, ctx context.Context, admin *pgx.Conn, studentA, studentB int64) {
	t.Helper()
	var conversationA, conversationB, participantA, participantB, messageA, messageB int64
	if err := admin.QueryRow(ctx, `
		INSERT INTO "user".conversations(student_id) VALUES ($1) RETURNING id
	`, studentA).Scan(&conversationA); err != nil {
		t.Fatalf("create conversation A: %v", err)
	}
	if err := admin.QueryRow(ctx, `
		INSERT INTO "user".conversations(student_id) VALUES ($1) RETURNING id
	`, studentB).Scan(&conversationB); err != nil {
		t.Fatalf("create conversation B: %v", err)
	}
	if err := admin.QueryRow(ctx, `
		INSERT INTO "user".conversation_participants(conversation_id, student_id)
		VALUES ($1, $2) RETURNING id
	`, conversationA, studentA).Scan(&participantA); err != nil {
		t.Fatalf("create participant A: %v", err)
	}
	if err := admin.QueryRow(ctx, `
		INSERT INTO "user".conversation_participants(conversation_id, student_id)
		VALUES ($1, $2) RETURNING id
	`, conversationB, studentB).Scan(&participantB); err != nil {
		t.Fatalf("create participant B: %v", err)
	}
	if err := admin.QueryRow(ctx, `
		INSERT INTO "user".conversation_messages(conversation_id, sender_participant_id, body_text)
		VALUES ($1, $2, 'User PostgreSQL integration message')
		RETURNING id
	`, conversationA, participantA).Scan(&messageA); err != nil {
		t.Fatalf("create conversation message: %v", err)
	}
	if err := admin.QueryRow(ctx, `
		INSERT INTO "user".conversation_messages(conversation_id, sender_participant_id, body_text)
		VALUES ($1, $2, 'User PostgreSQL integration message B')
		RETURNING id
	`, conversationB, participantB).Scan(&messageB); err != nil {
		t.Fatalf("create conversation message B: %v", err)
	}
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".conversation_message_reads(message_id, participant_id, conversation_id)
		VALUES ($1, $2, $3)
	`, messageA, participantB, conversationA); err == nil {
		t.Error("conversation_message_reads accepted a participant from a different conversation")
	}
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".conversation_messages(conversation_id, sender_participant_id, body_text)
		VALUES ($1, $2, 'invalid cross-conversation sender')
	`, conversationA, participantB); err == nil {
		t.Error("conversation_messages accepted a sender from a different conversation")
	}

	var waitA, waitB int64
	if err := admin.QueryRow(ctx, `
		INSERT INTO "user".conversation_response_waits (
			conversation_id, student_message_id, first_reminder_at, second_reminder_at, escalation_at
		)
		VALUES ($1, $2, clock_timestamp() + interval '1 hour',
		        clock_timestamp() + interval '2 hours',
		        clock_timestamp() + interval '3 hours')
		RETURNING id
	`, conversationA, messageA).Scan(&waitA); err != nil {
		t.Fatalf("create response wait A: %v", err)
	}
	if err := admin.QueryRow(ctx, `
		INSERT INTO "user".conversation_response_waits (
			conversation_id, student_message_id, first_reminder_at, second_reminder_at, escalation_at
		)
		VALUES ($1, $2, clock_timestamp() + interval '1 hour',
		        clock_timestamp() + interval '2 hours',
		        clock_timestamp() + interval '3 hours')
		RETURNING id
	`, conversationB, messageB).Scan(&waitB); err != nil {
		t.Fatalf("create response wait B: %v", err)
	}
	var waitAGeneration int
	if err := admin.QueryRow(ctx, `
		SELECT generation FROM "user".conversation_response_waits WHERE id = $1
	`, waitA).Scan(&waitAGeneration); err != nil {
		t.Fatalf("read response wait A generation: %v", err)
	}
	// Seed the pending delivery that the generation-refresh operation must
	// retire. Without this fixture, the later assertion queried a row that
	// had never been inserted and failed with pgx.ErrNoRows.
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".conversation_message_deliveries (
			message_id, channel, response_wait_id, response_wait_generation
		)
		VALUES ($1, 'curator_reminder_4h', $2, $3)
	`, messageA, waitA, waitAGeneration); err != nil {
		t.Fatalf("create stale generation delivery fixture: %v", err)
	}
	var waitBGeneration int
	if err := admin.QueryRow(ctx, `
		SELECT generation FROM "user".conversation_response_waits WHERE id = $1
	`, waitB).Scan(&waitBGeneration); err != nil {
		t.Fatalf("read response wait B generation: %v", err)
	}
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".conversation_message_deliveries (
			message_id, channel, response_wait_id, response_wait_generation
		)
		VALUES ($1, 'curator_reminder_4h', $2, $3)
	`, messageA, waitB, waitBGeneration); err == nil {
		t.Error("conversation delivery accepted a response wait from a different conversation")
	}
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".conversation_message_deliveries (message_id, conversation_id, channel)
		VALUES ($1, $2, 'curator_reminder_4h')
	`, messageA, conversationB); err == nil {
		t.Error("conversation delivery accepted a conversation_id different from its message")
	}

	var messageA2 int64
	if err := admin.QueryRow(ctx, "INSERT INTO \"user\".conversation_messages(conversation_id, sender_participant_id, body_text) VALUES ($1, $2, 'User PostgreSQL integration follow-up message') RETURNING id", conversationA, participantA).Scan(&messageA2); err != nil {
		t.Fatalf("create follow-up message in conversation A: %v", err)
	}

	generationTx, err := admin.Begin(ctx)
	if err != nil {
		t.Fatalf("begin response wait generation refresh: %v", err)
	}
	var nextGeneration int
	if err := generationTx.QueryRow(ctx, "UPDATE \"user\".conversation_response_waits SET student_message_id = $2, generation = generation + 1, responded_at = NULL, updated_at = clock_timestamp() WHERE id = $1 RETURNING generation", waitA, messageA2).Scan(&nextGeneration); err != nil {
		_ = generationTx.Rollback(ctx)
		t.Fatalf("advance response wait generation: %v", err)
	}
	if _, err := generationTx.Exec(ctx, "UPDATE \"user\".conversation_message_deliveries SET delivery_status = CASE WHEN channel IN ('curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'admin_escalation') AND delivery_status IN ('pending', 'processing', 'retry', 'failed') THEN 'cancelled' ELSE delivery_status END, locked_at = CASE WHEN channel IN ('curator_transfer', 'curator_reminder_4h', 'curator_reminder_24h', 'admin_escalation') AND delivery_status IN ('pending', 'processing', 'retry', 'failed') THEN NULL ELSE locked_at END, response_wait_id = NULL, response_wait_generation = NULL, updated_at = now() WHERE response_wait_id = $1 AND response_wait_generation <> $2", waitA, nextGeneration); err != nil {
		_ = generationTx.Rollback(ctx)
		t.Fatalf("detach stale generation deliveries: %v", err)
	}
	if _, err := generationTx.Exec(ctx, "INSERT INTO \"user\".conversation_message_deliveries (message_id, channel, response_wait_id, response_wait_generation) VALUES ($1, 'curator_reminder_24h', $2, $3)", messageA2, waitA, nextGeneration); err != nil {
		_ = generationTx.Rollback(ctx)
		t.Fatalf("insert new generation delivery: %v", err)
	}
	if err := generationTx.Commit(ctx); err != nil {
		t.Fatalf("commit response wait generation refresh: %v", err)
	}

	var staleStatus string
	var staleWaitIDNull, staleGenerationNull bool
	if err := admin.QueryRow(ctx, "SELECT delivery_status, response_wait_id IS NULL, response_wait_generation IS NULL FROM \"user\".conversation_message_deliveries WHERE message_id = $1 AND channel = 'curator_reminder_4h'", messageA).Scan(&staleStatus, &staleWaitIDNull, &staleGenerationNull); err != nil {
		t.Fatalf("read stale generation delivery: %v", err)
	}
	if staleStatus != "cancelled" || !staleWaitIDNull || !staleGenerationNull {
		t.Errorf("stale delivery not retired: status=%q wait_null=%t generation_null=%t", staleStatus, staleWaitIDNull, staleGenerationNull)
	}
	var currentWaitID int64
	var currentWaitGeneration int
	if err := admin.QueryRow(ctx, "SELECT response_wait_id, response_wait_generation FROM \"user\".conversation_message_deliveries WHERE message_id = $1 AND channel = 'curator_reminder_24h'", messageA2).Scan(&currentWaitID, &currentWaitGeneration); err != nil {
		t.Fatalf("read current generation delivery: %v", err)
	}
	if currentWaitID != waitA || currentWaitGeneration != nextGeneration {
		t.Errorf("current delivery has wait/generation %d/%d, want %d/%d", currentWaitID, currentWaitGeneration, waitA, nextGeneration)
	}

	if _, err := admin.Exec(ctx, `
		DELETE FROM "user".conversation_response_waits WHERE id = $1
	`, waitA); err != nil {
		t.Fatalf("delete response wait and clear delivery reference: %v", err)
	}
	var currentWaitCleared bool
	if err := admin.QueryRow(ctx, "SELECT response_wait_id IS NULL AND response_wait_generation IS NULL FROM \"user\".conversation_message_deliveries WHERE message_id = $1 AND channel = 'curator_reminder_24h'", messageA2).Scan(&currentWaitCleared); err != nil {
		t.Fatalf("read current delivery after response wait deletion: %v", err)
	}
	if !currentWaitCleared {
		t.Error("deleting response wait did not clear the current delivery's composite reference")
	}
	var preservedConversation int64
	var clearedWaitID, clearedWaitGeneration bool
	if err := admin.QueryRow(ctx, `
		SELECT conversation_id, response_wait_id IS NULL, response_wait_generation IS NULL
		FROM "user".conversation_message_deliveries
		WHERE message_id = $1 AND channel = 'curator_reminder_4h'
	`, messageA).Scan(&preservedConversation, &clearedWaitID, &clearedWaitGeneration); err != nil {
		t.Fatalf("read delivery after deleting response wait: %v", err)
	}
	if preservedConversation != conversationA || !clearedWaitID || !clearedWaitGeneration {
		t.Errorf("response wait deletion left incompatible delivery state: conversation=%d wait_id_null=%t generation_null=%t",
			preservedConversation, clearedWaitID, clearedWaitGeneration)
	}
}

func assertTelegramReceiptIdempotency(t *testing.T, ctx context.Context, admin *pgx.Conn) {
	t.Helper()
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".telegram_update_receipts(bot_key, update_id)
		VALUES ('learning', 990000001)
	`); err != nil {
		t.Fatalf("insert Telegram update receipt: %v", err)
	}
	if _, err := admin.Exec(ctx, `
		INSERT INTO "user".telegram_update_receipts(bot_key, update_id)
		VALUES ('learning', 990000001)
	`); err == nil {
		t.Error("telegram_update_receipts accepted a duplicate (bot_key, update_id)")
	}
}
