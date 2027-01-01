package repo

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openAuthPostgresIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("AUTH_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("AUTH_TEST_DATABASE_URL is not set; real PostgreSQL Auth integration test skipped")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse AUTH_TEST_DATABASE_URL: %v", err)
	}
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = make(map[string]string)
	}
	config.ConnConfig.RuntimeParams["search_path"] = "pg_catalog, auth"
	config.MaxConns = 12
	config.MinConns = 1
	config.ConnConfig.ConnectTimeout = 5 * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("create Auth PostgreSQL test pool: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping Auth PostgreSQL test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestAAABootstrapAdministratorAllowsUnassignedStaffAndClosesAfterFirstAssignment(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	repository := NewStaffAuthRepository(pool)

	// A pre-existing inactive staff account without an administrator role must
	// not block installation of the first administrator.
	legacyPasswordHash, err := auth.HashPassword("LegacyStaff-Password-987!")
	if err != nil {
		t.Fatal(err)
	}
	legacyEmail := integrationEmail(t)
	legacyStaffID, err := repository.ProvisionStaffAccount(ctx, "Legacy curator", legacyEmail, legacyPasswordHash)
	if err != nil {
		t.Fatalf("provision unassigned legacy staff: %v", err)
	}

	// Bootstrap must never promote an existing non-admin account based only on
	// a matching environment email.
	if _, created, err := repository.BootstrapAdministrator(ctx, legacyEmail, legacyPasswordHash); !errors.Is(err, domain.ErrConflict) || created {
		t.Fatalf("bootstrap using an existing non-admin email: created=%v err=%v, want conflict", created, err)
	}

	adminEmail := integrationEmail(t)
	adminPasswordHash, err := auth.HashPassword("InitialAdmin-Password-987!")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, created, err := repository.BootstrapAdministrator(ctx, adminEmail, adminPasswordHash)
	if err != nil {
		t.Fatalf("bootstrap first administrator with existing non-admin staff: %v", err)
	}
	if !created || snapshot.StaffID <= 0 || snapshot.StaffID == legacyStaffID ||
		snapshot.AccountStatus != "active" || snapshot.AuthorizationRevision <= 0 ||
		!containsBootstrapRole(snapshot.Roles, "administrator") {
		t.Fatalf("unexpected first administrator bootstrap result: created=%v snapshot=%+v", created, snapshot)
	}

	var legacyStatus string
	var legacyPasswordStillUnchanged bool
	var legacyAdminAssignments int
	if err := pool.QueryRow(ctx, `
		SELECT account.auth_status,
		       account.password_hash = $2,
		       (SELECT count(*) FROM auth.staff_role_assignments assignment
		         JOIN auth.staff_roles role ON role.id = assignment.role_id
		        WHERE assignment.staff_id = account.staff_id
		          AND role.role_code = 'administrator')
		  FROM auth.staff_auth_accounts account
		 WHERE account.staff_id = $1
	`, legacyStaffID, legacyPasswordHash).Scan(&legacyStatus, &legacyPasswordStillUnchanged, &legacyAdminAssignments); err != nil {
		t.Fatalf("verify existing non-admin account after bootstrap: %v", err)
	}
	if legacyStatus != "inactive" || !legacyPasswordStillUnchanged || legacyAdminAssignments != 0 {
		t.Fatalf("bootstrap modified the existing non-admin account: status=%q password_unchanged=%t admin_assignments=%d",
			legacyStatus, legacyPasswordStillUnchanged, legacyAdminAssignments)
	}

	// Replaying bootstrap with changed environment credentials must return the
	// existing administrator without replacing its password.
	replacementPasswordHash, err := auth.HashPassword("ReplacementAdmin-Password-987!")
	if err != nil {
		t.Fatal(err)
	}
	replayed, replayCreated, err := repository.BootstrapAdministrator(ctx, adminEmail, replacementPasswordHash)
	if err != nil {
		t.Fatalf("replay first administrator bootstrap: %v", err)
	}
	if replayCreated || replayed.StaffID != snapshot.StaffID || replayed.AuthorizationRevision != snapshot.AuthorizationRevision {
		t.Fatalf("bootstrap replay changed identity or revision: created=%v snapshot=%+v first=%+v",
			replayCreated, replayed, snapshot)
	}
	var storedAdminPasswordHash string
	if err := pool.QueryRow(ctx,
		"SELECT password_hash FROM auth.staff_auth_accounts WHERE staff_id = $1",
		snapshot.StaffID,
	).Scan(&storedAdminPasswordHash); err != nil {
		t.Fatalf("read stored bootstrap administrator password hash: %v", err)
	}
	if storedAdminPasswordHash != adminPasswordHash {
		t.Fatal("bootstrap replay replaced the first administrator password")
	}

	// A historical administrator assignment permanently closes automatic
	// bootstrap, even if the original admin is later disabled and the role revoked.
	if _, err := pool.Exec(ctx,
		"UPDATE auth.staff_auth_accounts SET auth_status = 'inactive' WHERE staff_id = $1",
		snapshot.StaffID,
	); err != nil {
		t.Fatalf("deactivate bootstrap administrator fixture: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE auth.staff_role_assignments
		   SET revoked_at = clock_timestamp()
		 WHERE staff_id = $1 AND revoked_at IS NULL
		   AND role_id = (SELECT id FROM auth.staff_roles WHERE role_code = 'administrator')
	`, snapshot.StaffID); err != nil {
		t.Fatalf("revoke bootstrap administrator role fixture: %v", err)
	}
	secondEmail := integrationEmail(t)
	secondPasswordHash, err := auth.HashPassword("SecondAdmin-Password-987!")
	if err != nil {
		t.Fatal(err)
	}
	_, secondCreated, err := repository.BootstrapAdministrator(ctx, secondEmail, secondPasswordHash)
	if err != nil {
		t.Fatalf("bootstrap after administrator deactivation/revocation: %v", err)
	}
	if secondCreated {
		t.Fatal("bootstrap created a second administrator after a historical administrator assignment")
	}
	var secondEmailCount int
	if err := pool.QueryRow(ctx,
		"SELECT count(*) FROM auth.staff_auth_accounts WHERE lower(login_email) = lower($1)",
		secondEmail,
	).Scan(&secondEmailCount); err != nil {
		t.Fatalf("verify no second bootstrap account was created: %v", err)
	}
	if secondEmailCount != 0 {
		t.Fatalf("bootstrap created %d second administrator accounts after the bootstrap window closed", secondEmailCount)
	}
}

func TestPostgreSQLAuthSchemaAndRepositoryLifecycle(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	repository := NewStaffAuthRepository(pool)

	if err := repository.CheckReady(ctx); err != nil {
		t.Fatalf("Auth database readiness: %v", err)
	}
	var currentRole, sessionRole, databaseName string
	var superuser, bypassRLS bool
	if err := pool.QueryRow(ctx, `
		SELECT current_user, session_user, current_database(), role.rolsuper, role.rolbypassrls
		  FROM pg_catalog.pg_roles role
		 WHERE role.rolname = current_user
	`).Scan(&currentRole, &sessionRole, &databaseName, &superuser, &bypassRLS); err != nil {
		t.Fatal(err)
	}
	if currentRole != "auth_runtime" || sessionRole != "auth_runtime" ||
		databaseName != "tele_arch" || superuser || bypassRLS {
		t.Fatalf("unsafe Auth database session: current=%q session=%q database=%q superuser=%t bypassrls=%t",
			currentRole, sessionRole, databaseName, superuser, bypassRLS)
	}

	passwordHash, err := auth.HashPassword("AuthIntegrationTest-Only-Password-987!")
	if err != nil {
		t.Fatal(err)
	}
	adminEmail := integrationEmail(t)
	targetEmail := integrationEmail(t)
	adminID, err := repository.ProvisionStaffAccount(ctx, "Legacy display name must not persist", adminEmail, passwordHash)
	if err != nil {
		t.Fatalf("provision administrator account: %v", err)
	}
	assertAuthSchemaConstraintsAndIndexes(t, ctx, pool, adminID)
	assertProvisionedAccountTimestamps(t, ctx, pool, adminID)
	targetID, err := repository.ProvisionStaffAccount(ctx, "Target display name must not persist", targetEmail, passwordHash)
	if err != nil {
		t.Fatalf("provision target account: %v", err)
	}
	assertProvisionedAccountTimestamps(t, ctx, pool, targetID)
	if _, err := pool.Exec(ctx, "UPDATE auth.staff_auth_accounts SET auth_status = 'active' WHERE staff_id = $1", adminID); err != nil {
		t.Fatalf("activate integration administrator fixture: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_role_assignments(staff_id, role_id)
		SELECT $1, id FROM auth.staff_roles WHERE role_code = 'administrator'
	`, adminID); err != nil {
		t.Fatalf("assign integration administrator role: %v", err)
	}

	credentials, err := repository.GetCredentialsByEmail(ctx, adminEmail)
	if err != nil {
		t.Fatalf("read administrator credentials: %v", err)
	}
	if credentials.ID != adminID || credentials.Email != adminEmail ||
		credentials.PasswordHash != passwordHash || credentials.DisplayName != "" ||
		credentials.AccountStatus != "active" {
		t.Fatalf("unexpected Auth credential projection: %#v", credentials)
	}
	if _, err := repository.ProvisionStaffAccount(ctx, "Duplicate", adminEmail, passwordHash); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate login email error = %v, want ErrConflict", err)
	}

	roles, err := repository.ListStaffRoles(ctx)
	if err != nil {
		t.Fatalf("list seeded Auth roles: %v", err)
	}
	roleCodes := make(map[string]bool, len(roles))
	for _, role := range roles {
		roleCodes[role.Code] = true
	}
	if !roleCodes["administrator"] || !roleCodes["curator"] {
		t.Fatalf("expected administrator and curator roles, got %#v", roleCodes)
	}

	adminSnapshot, err := repository.GetStaffAuthorizationSnapshot(ctx, adminID)
	if err != nil {
		t.Fatalf("read administrator authorization snapshot: %v", err)
	}
	if adminSnapshot.AuthorizationRevision != 1 || !containsString(adminSnapshot.Roles, "administrator") {
		t.Fatalf("unexpected administrator authorization snapshot: %#v", adminSnapshot)
	}
	targetSnapshot, err := repository.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil {
		t.Fatalf("read new account authorization snapshot: %v", err)
	}
	if targetSnapshot.AuthorizationRevision != 1 || len(targetSnapshot.Roles) != 0 {
		t.Fatalf("unexpected new account authorization snapshot: %#v", targetSnapshot)
	}

	grantCommand := integrationUUID(t)
	revision, err := repository.GrantStaffRole(ctx, adminID, targetID, "curator", grantCommand, 1)
	if err != nil || revision != 2 {
		t.Fatalf("grant curator role: revision=%d err=%v", revision, err)
	}
	replayedRevision, err := repository.GrantStaffRole(ctx, adminID, targetID, "curator", grantCommand, 1)
	if err != nil || replayedRevision != revision {
		t.Fatalf("idempotent grant replay: revision=%d err=%v", replayedRevision, err)
	}
	targetSnapshot, err = repository.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil || targetSnapshot.AuthorizationRevision != 2 ||
		!containsString(targetSnapshot.Roles, "curator") {
		t.Fatalf("target authorization after grant: snapshot=%#v err=%v", targetSnapshot, err)
	}
	if _, err := repository.GrantStaffRole(ctx, adminID, targetID, "curator", integrationUUID(t), 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale authorization revision error = %v, want ErrConflict", err)
	}

	revokeCommand := integrationUUID(t)
	revision, err = repository.RevokeStaffRole(ctx, adminID, targetID, "curator", revokeCommand, 2)
	if err != nil || revision != 3 {
		t.Fatalf("revoke curator role: revision=%d err=%v", revision, err)
	}
	replayedRevision, err = repository.RevokeStaffRole(ctx, adminID, targetID, "curator", revokeCommand, 2)
	if err != nil || replayedRevision != revision {
		t.Fatalf("idempotent revoke replay: revision=%d err=%v", replayedRevision, err)
	}

	// Concurrent retries with one idempotency key converge to one committed change.
	concurrentCommand := integrationUUID(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, callErr := repository.GrantStaffRole(ctx, adminID, targetID, "curator", concurrentCommand, 3)
			if callErr != nil {
				errs <- callErr
				return
			}
			if got != 4 {
				errs <- fmt.Errorf("concurrent grant revision = %d, want 4", got)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for callErr := range errs {
		t.Errorf("concurrent idempotent grant: %v", callErr)
	}
	targetSnapshot, err = repository.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil || targetSnapshot.AuthorizationRevision != 4 ||
		!containsString(targetSnapshot.Roles, "curator") {
		t.Fatalf("target authorization after concurrent grant: snapshot=%#v err=%v", targetSnapshot, err)
	}

	// MFA enrollment is atomic across challenge consumption, credential state,
	// recovery-code hashes, session creation, and the Auth-local audit outbox.
	enrollHash := sha256.Sum256([]byte(integrationUUID(t)))
	pendingCiphertext := strings.Repeat("x", 64)
	challenge := domain.StaffMFAChallenge{
		StaffID: adminID, AuthVersion: credentials.AuthVersion,
		Type: "enroll", PendingSecretCiphertext: []byte(pendingCiphertext),
		ExpiresAt: time.Now().Add(4 * time.Minute),
	}
	if err := repository.CreateMFAChallenge(ctx, enrollHash, challenge); err != nil {
		t.Fatalf("create MFA enrollment challenge: %v", err)
	}
	if gotID, err := repository.GetMFAChallengeStaffID(ctx, enrollHash); err != nil || gotID != adminID {
		t.Fatalf("resolve MFA challenge staff: staffID=%d err=%v", gotID, err)
	}
	if got, err := repository.GetMFAChallenge(ctx, enrollHash); err != nil ||
		got.StaffID != adminID || got.Type != "enroll" {
		t.Fatalf("read MFA enrollment challenge: challenge=%#v err=%v", got, err)
	}
	recoveryHashes := integrationRecoveryHashes(t)
	firstSession := integrationSession(adminID, 1)
	if err := repository.CompleteMFAEnrollment(
		ctx, enrollHash, adminID, []byte(pendingCiphertext), 0, recoveryHashes, firstSession,
	); err != nil {
		t.Fatalf("complete MFA enrollment: %v", err)
	}
	var sessionCreatedAt, sessionLastSeenAt, sessionMFAVerifiedAt time.Time
	if err := pool.QueryRow(ctx, `
		SELECT created_at, last_seen_at, mfa_verified_at
		FROM auth.staff_sessions
		WHERE token_hash = $1
	`, firstSession.TokenHash[:]).Scan(
		&sessionCreatedAt, &sessionLastSeenAt, &sessionMFAVerifiedAt,
	); err != nil {
		t.Fatalf("read MFA enrollment session timestamps: %v", err)
	}
	if !sessionCreatedAt.Equal(sessionLastSeenAt) ||
		!sessionCreatedAt.Equal(sessionMFAVerifiedAt) {
		t.Fatalf("MFA enrollment session timestamps differ: created_at=%s last_seen_at=%s mfa_verified_at=%s",
			sessionCreatedAt, sessionLastSeenAt, sessionMFAVerifiedAt)
	}
	if ciphertext, err := repository.GetMFASecretCiphertext(ctx, adminID); err != nil ||
		string(ciphertext) != pendingCiphertext {
		t.Fatalf("read encrypted MFA secret: len=%d err=%v", len(ciphertext), err)
	}
	identity, err := repository.GetActiveSessionByTokenHash(ctx, firstSession.TokenHash)
	if err != nil {
		t.Fatalf("validate MFA enrollment session: %v", err)
	}
	if !identity.MFAAuthenticated || identity.AuthorizationRevision != 1 ||
		!containsString(identity.Roles, "administrator") || identity.DisplayName != "" {
		t.Fatalf("unexpected session identity projection: %#v", identity)
	}
	sessions, err := repository.ListActiveSessions(ctx, adminID, firstSession.TokenHash, time.Hour)
	if err != nil || len(sessions) != 1 || !sessions[0].IsCurrent {
		t.Fatalf("list active sessions: sessions=%#v err=%v", sessions, err)
	}

	// A recovery code is one-time and a successful recovery login creates
	// a fresh MFA-authenticated session in the same transaction.
	if _, err := pool.Exec(ctx, `
		UPDATE auth.staff_auth_accounts
		   SET mfa_challenge_last_issued_at = now() - INTERVAL '11 seconds'
		 WHERE staff_id = $1
	`, adminID); err != nil {
		t.Fatalf("reset MFA challenge issuance throttle fixture: %v", err)
	}
	loginHash := sha256.Sum256([]byte(integrationUUID(t)))
	loginChallenge := domain.StaffMFAChallenge{
		StaffID: adminID, AuthVersion: credentials.AuthVersion,
		Type: "login", ExpiresAt: time.Now().Add(4 * time.Minute),
	}
	if err := repository.CreateMFAChallenge(ctx, loginHash, loginChallenge); err != nil {
		t.Fatalf("create MFA login challenge: %v", err)
	}
	if _, err := repository.GetMFAChallenge(ctx, loginHash); err != nil {
		t.Fatalf("consume MFA login attempt: %v", err)
	}
	secondSession := integrationSession(adminID, 2)
	if err := repository.CompleteMFALogin(
		ctx, loginHash, adminID, nil, &recoveryHashes[0], secondSession,
	); err != nil {
		t.Fatalf("complete recovery-code MFA login: %v", err)
	}
	if _, err := repository.GetActiveSessionByTokenHash(ctx, firstSession.TokenHash); err != nil {
		t.Fatalf("first session remains active after recovery-code login: %v", err)
	}
	if _, err := repository.GetActiveSessionByTokenHash(ctx, secondSession.TokenHash); err != nil {
		t.Fatalf("validate recovery-code session: %v", err)
	}

	rotationID, err := repository.StartStaffMFADeviceRotation(
		ctx, adminID, secondSession.TokenHash, 1, []byte(strings.Repeat("r", 64)), time.Now().Add(4*time.Minute),
	)
	if err != nil {
		t.Fatalf("start trusted-device rotation: %v", err)
	}
	rotation, err := repository.GetStaffMFADeviceRotation(ctx, adminID, rotationID)
	if err != nil || rotation.ID != rotationID || rotation.Attempts != 1 {
		t.Fatalf("read trusted-device rotation: rotation=%#v err=%v", rotation, err)
	}
	if err := repository.CancelStaffMFADeviceRotation(ctx, adminID, rotationID, secondSession.TokenHash); err != nil {
		t.Fatalf("cancel trusted-device rotation: %v", err)
	}

	// A subsequent replacement can be completed. The old recovery set is
	// invalidated atomically and the new encrypted seed becomes active.
	secondRotationID, err := repository.StartStaffMFADeviceRotation(
		ctx, adminID, secondSession.TokenHash, 2, []byte(strings.Repeat("n", 64)), time.Now().Add(4*time.Minute),
	)
	if err != nil {
		t.Fatalf("start second trusted-device rotation: %v", err)
	}
	if _, err := repository.GetStaffMFADeviceRotation(ctx, adminID, secondRotationID); err != nil {
		t.Fatalf("increment second trusted-device rotation attempt: %v", err)
	}
	newRecoveryHashes := integrationRecoveryHashes(t)
	if err := repository.CompleteStaffMFADeviceRotation(
		ctx, adminID, secondRotationID, secondSession.TokenHash, 3, newRecoveryHashes,
	); err != nil {
		t.Fatalf("complete trusted-device rotation: %v", err)
	}
	newCiphertext, err := repository.GetMFASecretCiphertext(ctx, adminID)
	if err != nil || string(newCiphertext) != strings.Repeat("n", 64) {
		t.Fatalf("new MFA device secret not active: len=%d err=%v", len(newCiphertext), err)
	}
	var remainingRecoveryCodes int
	if err := pool.QueryRow(ctx,
		"SELECT count(*) FROM auth.staff_mfa_recovery_codes WHERE staff_id = $1",
		adminID,
	).Scan(&remainingRecoveryCodes); err != nil || remainingRecoveryCodes != len(newRecoveryHashes) {
		t.Fatalf("replacement recovery-code set: count=%d err=%v", remainingRecoveryCodes, err)
	}

	if err := repository.RevokeSessionByTokenHash(ctx, secondSession.TokenHash); err != nil {
		t.Fatalf("revoke MFA session: %v", err)
	}
	if _, err := repository.GetActiveSessionByTokenHash(ctx, secondSession.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked session validation error = %v, want ErrNotFound", err)
	}

	// Serialize reciprocal administrator deactivation attempts. Exactly one
	// operation may complete; the second actor must observe that it is no longer
	// an active administrator rather than leaving the system without admins.
	if err := repository.SetStaffAccountStatus(ctx, adminID, targetID, "active"); err != nil {
		t.Fatalf("activate target after role grant: %v", err)
	}
	adminRevision, err := repository.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil {
		t.Fatalf("read activated target revision: %v", err)
	}
	if _, err := repository.GrantStaffRole(
		ctx, adminID, targetID, "administrator", integrationUUID(t),
		adminRevision.AuthorizationRevision,
	); err != nil {
		t.Fatalf("grant second administrator role: %v", err)
	}

	var activeAdministratorsBefore int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		  FROM auth.staff_auth_accounts account
		  JOIN auth.staff_role_assignments assignment
		    ON assignment.staff_id = account.staff_id AND assignment.revoked_at IS NULL
		  JOIN auth.staff_roles role ON role.id = assignment.role_id
		 WHERE account.auth_status = 'active' AND role.role_code = 'administrator'
	`).Scan(&activeAdministratorsBefore); err != nil {
		t.Fatalf("count active administrators before reciprocal deactivation: %v", err)
	}
	if activeAdministratorsBefore < 2 {
		t.Fatalf("reciprocal-deactivation fixture has %d active administrators, want at least 2", activeAdministratorsBefore)
	}

	type statusMutationResult struct{ err error }
	statusResults := make(chan statusMutationResult, 2)
	var statusWG sync.WaitGroup
	statusWG.Add(2)
	go func() {
		defer statusWG.Done()
		statusResults <- statusMutationResult{err: repository.SetStaffAccountStatus(ctx, adminID, targetID, "inactive")}
	}()
	go func() {
		defer statusWG.Done()
		statusResults <- statusMutationResult{err: repository.SetStaffAccountStatus(ctx, targetID, adminID, "inactive")}
	}()
	statusWG.Wait()
	close(statusResults)
	successes, denied := 0, 0
	for result := range statusResults {
		switch {
		case result.err == nil:
			successes++
		case errors.Is(result.err, domain.ErrInvalidState):
			denied++
		default:
			t.Errorf("unexpected reciprocal administrator deactivation error: %v", result.err)
		}
	}
	if successes != 1 || denied != 1 {
		t.Fatalf("reciprocal administrator deactivation results: success=%d denied=%d, want 1 each", successes, denied)
	}
	var activeAdministrators int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		  FROM auth.staff_auth_accounts account
		  JOIN auth.staff_role_assignments assignment
		    ON assignment.staff_id = account.staff_id AND assignment.revoked_at IS NULL
		  JOIN auth.staff_roles role ON role.id = assignment.role_id
		 WHERE account.auth_status = 'active' AND role.role_code = 'administrator'
	`).Scan(&activeAdministrators); err != nil || activeAdministrators != activeAdministratorsBefore-1 {
		t.Fatalf("active administrator count after reciprocal deactivation: %d err=%v, want baseline %d minus exactly one", activeAdministrators, err, activeAdministratorsBefore)
	}
}

func TestPostgreSQLAuthRuntimeSecurityBoundary(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	checks := []struct {
		query string
		want  bool
	}{
		{"SELECT has_schema_privilege('auth_runtime', 'auth', 'USAGE')", true},
		{"SELECT has_schema_privilege('auth_runtime', 'auth', 'CREATE')", false},
		{"SELECT has_schema_privilege('auth_runtime', 'public', 'CREATE')", false},
		{"SELECT has_schema_privilege('auth_runtime', 'user', 'USAGE')", false},
		{"SELECT has_schema_privilege('auth_runtime', 'lessons', 'USAGE')", false},
		{"SELECT has_table_privilege('auth_runtime', 'auth.audit_outbox', 'SELECT')", false},
		{"SELECT has_table_privilege('auth_runtime', 'platform.security_context_keys', 'SELECT')", false},
		{"SELECT has_table_privilege('auth_runtime', 'public.tele_arch_schema_migrations', 'SELECT')", false},
		{"SELECT has_function_privilege('auth_runtime', 'platform.verify_rls_context(text,text,text,text,text,text)', 'EXECUTE')", true},
		{"SELECT NOT relrowsecurity AND NOT relforcerowsecurity FROM pg_catalog.pg_class WHERE oid = 'auth.staff_auth_accounts'::regclass", true},
	}
	for _, check := range checks {
		var got bool
		if err := pool.QueryRow(ctx, check.query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", check.query, err)
		}
		if got != check.want {
			t.Errorf("%s = %t, want %t", check.query, got, check.want)
		}
	}

	for _, statement := range []string{
		"SELECT * FROM auth.audit_outbox",
		"SELECT key_material FROM platform.security_context_keys",
		"SELECT * FROM platform.audit_events",
		"SELECT * FROM public.staff_accounts",
		"SELECT * FROM public.staff_roles",
		"SELECT * FROM public.staff_role_assignments",
		"SELECT * FROM public.staff_sessions",
		"SELECT * FROM public.staff_mfa_challenges",
		"SELECT * FROM public.staff_mfa_recovery_codes",
		"SELECT * FROM public.staff_mfa_device_rotations",
		"SELECT * FROM public.audit_events",
		"SELECT * FROM \"user\".staff_profiles",
		"SELECT * FROM lessons.lessons",
		"CREATE TABLE auth.auth_runtime_probe(id integer)",
		"CREATE TABLE public.auth_runtime_probe(id integer)",
		"SET ROLE auth_owner",
		"SET ROLE tele_arch_migrator",
		"INSERT INTO public.tele_arch_schema_migrations(version,name,checksum,execution_duration_ns) VALUES (999999,'forbidden',repeat('0',64),0)",
	} {
		if _, err := pool.Exec(ctx, statement); err == nil {
			t.Errorf("auth_runtime unexpectedly executed: %s", statement)
		}
	}

	// PostgreSQL may emit only a WARNING when a role attempts a GRANT
	// without grant-option. Assert the resulting privileges, not command status.
	var tableOwner string
	var runtimeHasGrantOption, runtimeCanAssumeOwner bool
	if err := pool.QueryRow(ctx, `
		SELECT pg_catalog.pg_get_userbyid(class.relowner),
		       pg_catalog.has_table_privilege('auth_runtime', 'auth.staff_auth_accounts', 'SELECT WITH GRANT OPTION'),
		       pg_catalog.pg_has_role('auth_runtime', 'auth_owner', 'MEMBER')
		  FROM pg_catalog.pg_class class
		 WHERE class.oid = 'auth.staff_auth_accounts'::regclass
	`).Scan(&tableOwner, &runtimeHasGrantOption, &runtimeCanAssumeOwner); err != nil {
		t.Fatalf("inspect Auth runtime table ownership and grant-option: %v", err)
	}
	if tableOwner != "auth_owner" || runtimeHasGrantOption || runtimeCanAssumeOwner {
		t.Fatalf("Auth runtime has unexpected ownership/escalation path: owner=%q grant_option=%t owner_membership=%t",
			tableOwner, runtimeHasGrantOption, runtimeCanAssumeOwner)
	}
	_, _ = pool.Exec(ctx, "GRANT SELECT ON auth.staff_auth_accounts TO user_runtime")
	var userRuntimeCanRead bool
	if err := pool.QueryRow(ctx,
		"SELECT pg_catalog.has_table_privilege('user_runtime', 'auth.staff_auth_accounts', 'SELECT')",
	).Scan(&userRuntimeCanRead); err != nil {
		t.Fatalf("inspect user_runtime access after attempted grant: %v", err)
	}
	if userRuntimeCanRead {
		t.Fatal("auth_runtime escalated privileges by granting Auth account access to user_runtime")
	}

	// Unsigned identity GUCs are not accepted as a substitute for the C2
	// transaction-bound signed context. Auth itself intentionally installs no
	// actor RLS context because pre-authentication credential lookup is global.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_student_id', 'student-forged', true)"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	var claims []byte
	err = tx.QueryRow(ctx,
		"SELECT platform.current_rls_context('lessons','lessons','student_answers','select','student')",
	).Scan(&claims)
	_ = tx.Rollback(ctx)
	if err == nil {
		t.Fatal("unsigned custom GUC was accepted as an RLS identity")
	}

	// Transaction-local settings must be cleared on rollback and cannot leak
	// through a pooled backend to the next borrower.
	tx, err = conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('app.rls_context', 'invalid.signed.context', true)"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var contextValue string
	if err := conn.QueryRow(ctx, "SELECT COALESCE(pg_catalog.current_setting('app.rls_context', true), '')").Scan(&contextValue); err != nil {
		t.Fatal(err)
	}
	if contextValue != "" {
		t.Fatalf("transaction-local RLS context leaked after rollback: %q", contextValue)
	}
}

func integrationEmail(t *testing.T) string {
	t.Helper()
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw[:]) + "@auth-integration.invalid"
}

func integrationUUID(t *testing.T) string {
	t.Helper()
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
}

func integrationIdempotencyKey(t *testing.T) string {
	t.Helper()
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw[:])
}

func integrationRecoveryHashes(t *testing.T) [][32]byte {
	t.Helper()
	hashes := make([][32]byte, 10)
	for i := range hashes {
		hashes[i] = sha256.Sum256([]byte(fmt.Sprintf("auth-test-recovery-%d-%s", i, integrationUUID(t))))
	}
	return hashes
}

func integrationSession(staffID int64, seed byte) domain.StaffSession {
	var tokenHash, csrfHash [32]byte
	for i := range tokenHash {
		tokenHash[i] = seed + byte(i)
		csrfHash[i] = seed + byte(i) + 32
	}
	return domain.StaffSession{
		StaffID: staffID, TokenHash: tokenHash, CSRFTokenHash: csrfHash,
		ExpiresAt: time.Now().Add(2 * time.Hour),
		UserAgent: "auth-postgresql-integration-test",
		IPAddress: "127.0.0.1",
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}


func assertAuthSchemaConstraintsAndIndexes(t *testing.T, ctx context.Context, pool *pgxpool.Pool, validStaffID int64) {
	t.Helper()
	requiredIndexes := []string{
		"staff_auth_accounts_login_email_uq",
		"staff_role_assignments_active_uq",
		"staff_sessions_token_hash_uq",
		"staff_mfa_challenges_token_hash_uq",
		"staff_mfa_device_rotations_one_pending_uq",
		"security_events_actor_action_time_idx",
		"auth_audit_outbox_pending_idx",
	}
	for _, index := range requiredIndexes {
		var exists bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				  FROM pg_catalog.pg_indexes
				 WHERE schemaname = 'auth' AND indexname = $1
			)
		`, index).Scan(&exists); err != nil {
			t.Fatalf("inspect Auth index %s: %v", index, err)
		}
		if !exists {
			t.Errorf("required Auth index %s does not exist", index)
		}
	}

	requiredConstraints := []string{
		"staff_auth_accounts_password_hash_format",
		"staff_auth_accounts_mfa_state",
		"staff_role_assignments_revocation_time",
		"staff_sessions_token_hash_size",
		"staff_mfa_challenges_attempts",
		"staff_mfa_recovery_codes_hash_size",
		"staff_mfa_device_rotations_ciphertext",
	}
	for _, constraint := range requiredConstraints {
		var exists bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				  FROM pg_catalog.pg_constraint constraint_row
				  JOIN pg_catalog.pg_namespace namespace
				    ON namespace.oid = constraint_row.connamespace
				 WHERE namespace.nspname = 'auth'
				   AND constraint_row.conname = $1
				   AND constraint_row.convalidated
			)
		`, constraint).Scan(&exists); err != nil {
			t.Fatalf("inspect Auth constraint %s: %v", constraint, err)
		}
		if !exists {
			t.Errorf("required validated Auth constraint %s does not exist", constraint)
		}
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_sessions(staff_id, token_hash, csrf_token_hash, expires_at)
		VALUES ($1, decode('00','hex'), decode(repeat('00',32),'hex'), now() + interval '1 hour')
	`, validStaffID); err == nil {
		t.Error("staff_sessions accepted a token digest with invalid length")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_mfa_recovery_codes(staff_id, code_hash)
		VALUES (9223372036854770000, decode(repeat('00',32),'hex'))
	`); err == nil {
		t.Error("MFA recovery code accepted a reference to a missing Auth account")
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_auth_accounts(login_email, password_hash)
		VALUES ($1, 'this-is-a-plaintext-password-that-must-never-be-stored')
	`, integrationEmail(t)); err == nil {
		t.Error("Auth schema accepted a non-PBKDF2 password value")
	}
}

func TestPostgreSQLAuthLegacySecurityStateBackfill(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var fixtureExists bool
	if err := pool.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM auth.staff_auth_accounts WHERE staff_id = 900001)",
	).Scan(&fixtureExists); err != nil {
		t.Fatal(err)
	}
	if !fixtureExists {
		t.Skip("legacy cutover fixture is not installed; no legacy security state to assert")
	}

	repository := NewStaffAuthRepository(pool)
	credentials, err := repository.GetCredentialsByID(ctx, 900001)
	if err != nil {
		t.Fatalf("read backfilled credentials: %v", err)
	}
	if credentials.Email != "legacy-auth@example.test" ||
		credentials.AccountStatus != "active" ||
		!credentials.MFAEnabled ||
		credentials.DisplayName != "" {
		t.Fatalf("legacy credential state was not preserved: %#v", credentials)
	}

	var sessionHash, challengeHash [32]byte
	for i := range sessionHash {
		sessionHash[i] = 1
		challengeHash[i] = 3
	}
	identity, err := repository.GetActiveSessionByTokenHash(ctx, sessionHash)
	if err != nil {
		t.Fatalf("validate backfilled session: %v", err)
	}
	if identity.StaffID != 900001 || !identity.MFAAuthenticated ||
		identity.Email != "legacy-auth@example.test" {
		t.Fatalf("backfilled session identity mismatch: %#v", identity)
	}
	sessions, err := repository.ListActiveSessions(ctx, 900001, sessionHash, time.Hour)
	if err != nil || len(sessions) != 1 || sessions[0].ID != 900011 {
		t.Fatalf("backfilled session ID/state: sessions=%#v err=%v", sessions, err)
	}

	challengeStaffID, err := repository.GetMFAChallengeStaffID(ctx, challengeHash)
	if err != nil || challengeStaffID != 900001 {
		t.Fatalf("backfilled MFA challenge: staffID=%d err=%v", challengeStaffID, err)
	}

	var recoveryHash []byte
	if err := pool.QueryRow(ctx,
		"SELECT code_hash FROM auth.staff_mfa_recovery_codes WHERE staff_id = 900001",
	).Scan(&recoveryHash); err != nil {
		t.Fatalf("read backfilled recovery-code digest: %v", err)
	}
	if len(recoveryHash) != 32 || recoveryHash[0] != 4 {
		t.Fatalf("recovery-code digest was not preserved: %x", recoveryHash)
	}

	rotation, err := repository.GetStaffMFADeviceRotation(ctx, 900001, 900021)
	if err != nil {
		t.Fatalf("read backfilled trusted-device rotation: %v", err)
	}
	if rotation.ID != 900021 || rotation.StaffID != 900001 ||
		len(rotation.PendingSecretCiphertext) != 64 || rotation.Attempts != 1 {
		t.Fatalf("backfilled trusted-device rotation mismatch: %#v", rotation)
	}

	var cooldownEvents int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		  FROM auth.security_events
		 WHERE actor_staff_id = 900001 AND action = 'staff.mfa.reset'
	`).Scan(&cooldownEvents); err != nil {
		t.Fatalf("read backfilled MFA reset cooldown: %v", err)
	}
	if cooldownEvents != 1 {
		t.Fatalf("backfilled MFA reset cooldown events = %d, want 1", cooldownEvents)
	}
}

func assertProvisionedAccountTimestamps(t *testing.T, ctx context.Context, pool *pgxpool.Pool, staffID int64) {
	t.Helper()
	var ordered bool
	if err := pool.QueryRow(ctx, `
		SELECT created_at <= updated_at
		  FROM auth.staff_auth_accounts
		 WHERE staff_id = $1
	`, staffID).Scan(&ordered); err != nil {
		t.Fatalf("read provisioning timestamps for staff %d: %v", staffID, err)
	}
	if !ordered {
		t.Fatalf("provisioned account %d has updated_at earlier than created_at", staffID)
	}
}
