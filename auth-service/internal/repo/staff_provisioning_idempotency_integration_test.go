package repo

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

func TestPostgreSQLBootstrapAdministratorAllowsUnassignedStaffAndClosesAfterFirstAssignment(t *testing.T) {
	pool := openAuthBootstrapPostgresIntegrationPool(t)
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

func TestPostgreSQLStaffProvisioningIdempotencyAndCredentialReplay(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	repository := NewStaffAuthRepository(pool)

	adminPasswordHash, err := auth.HashPassword("StaffProvisionAdmin-Password-987!")
	if err != nil { t.Fatal(err) }
	adminID, err := repository.ProvisionStaffAccount(ctx, "Admin", integrationEmail(t), adminPasswordHash)
	if err != nil { t.Fatalf("provision admin: %v", err) }
	if _, err := pool.Exec(ctx, "UPDATE auth.staff_auth_accounts SET auth_status = 'active' WHERE staff_id = $1", adminID); err != nil {
		t.Fatalf("activate admin: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO auth.staff_role_assignments(staff_id, role_id) SELECT $1, id FROM auth.staff_roles WHERE role_code = 'administrator'", adminID); err != nil {
		t.Fatalf("assign administrator role: %v", err)
	}

	key := sha256.Sum256([]byte("staff-provision-key-integration-001"))
	fingerprint := sha256.Sum256([]byte("same-normalized-staff-request"))
	targetEmail := "curator-" + integrationEmail(t)
	passwordHash, err := auth.HashPassword("temporary-staff-password-for-idempotency")
	if err != nil { t.Fatal(err) }
	credentialDigest := sha256.Sum256([]byte(passwordHash))
	temporaryPasswordDigest := sha256.Sum256([]byte("temporary-staff-password-for-idempotency"))
	staffID, err := repository.ProvisionStaffAccountWithIdempotencyKey(
		ctx, adminID, "Curator", targetEmail, "curator",
		key[:], fingerprint[:], passwordHash, credentialDigest[:], temporaryPasswordDigest[:],
	)
	if err != nil { t.Fatalf("first idempotent provision: %v", err) }
	assertProvisionedAccountTimestamps(t, ctx, pool, staffID)

	// HashPassword uses a fresh salt. A replay hashes the same plaintext again;
	// the repository keeps the original password hash while checking its digest.
	rehashedPassword, err := auth.HashPassword("temporary-staff-password-for-idempotency")
	if err != nil { t.Fatal(err) }
	rehashedDigest := sha256.Sum256([]byte(rehashedPassword))
	replayedID, err := repository.ProvisionStaffAccountWithIdempotencyKey(
		ctx, adminID, "Curator", targetEmail, "curator",
		key[:], fingerprint[:], rehashedPassword, rehashedDigest[:], temporaryPasswordDigest[:],
	)
	if err != nil || replayedID != staffID {
		t.Fatalf("replayed provision: id=%d err=%v, want %d", replayedID, err, staffID)
	}

	// A rotated server secret changes the deterministic password. It must not
	// return a password that does not match the existing Auth credential hash.
	otherPasswordDigest := sha256.Sum256([]byte("password-derived-from-a-rotated-server-secret"))
	if _, err := repository.ProvisionStaffAccountWithIdempotencyKey(
		ctx, adminID, "Curator", targetEmail, "curator",
		key[:], fingerprint[:], rehashedPassword, rehashedDigest[:], otherPasswordDigest[:],
	); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("replay after server secret rotation error = %v, want conflict", err)
	}

	otherFingerprint := sha256.Sum256([]byte("different-request"))
	if _, err := repository.ProvisionStaffAccountWithIdempotencyKey(
		ctx, adminID, "Other", "other-"+integrationEmail(t), "administrator",
		key[:], otherFingerprint[:], passwordHash, credentialDigest[:], temporaryPasswordDigest[:],
	); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("same key with different payload error = %v, want conflict", err)
	}

	changedPasswordHash, err := auth.HashPassword("rotated-staff-password-after-create")
	if err != nil { t.Fatal(err) }
	if _, err := pool.Exec(ctx, "UPDATE auth.staff_auth_accounts SET password_hash = $2 WHERE staff_id = $1", staffID, changedPasswordHash); err != nil {
		t.Fatalf("rotate target password: %v", err)
	}
	if _, err := repository.ProvisionStaffAccountWithIdempotencyKey(
		ctx, adminID, "Curator", targetEmail, "curator",
		key[:], fingerprint[:], rehashedPassword, rehashedDigest[:], temporaryPasswordDigest[:],
	); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("replay after credential rotation error = %v, want conflict", err)
	}

	// Activation and the durable completion marker must be atomic. A later
	// deactivation must survive a replay of the original create operation.
	roleCommandKey := integrationIdempotencyKey(t)
	if _, err := repository.GrantStaffRoleWithMetadata(
		ctx, adminID, staffID, "curator", roleCommandKey,
		"staff-provision-role-request", "staff-provision-role-correlation", 1,
	); err != nil {
		t.Fatalf("grant initial curator role: %v", err)
	}
	activated, err := repository.ActivateStaffAccountForProvisioning(ctx, adminID, staffID, key[:])
	if err != nil || !activated {
		t.Fatalf("first provisioning activation: completed=%v err=%v", activated, err)
	}
	if err := repository.SetStaffAccountStatus(ctx, adminID, staffID, "inactive"); err != nil {
		t.Fatalf("deactivate target after provisioning: %v", err)
	}
	afterDeactivation, err := repository.GetStaffAuthorizationSnapshot(ctx, staffID)
	if err != nil {
		t.Fatalf("read target after deactivation: %v", err)
	}
	activated, err = repository.ActivateStaffAccountForProvisioning(ctx, adminID, staffID, key[:])
	if err != nil || !activated {
		t.Fatalf("replayed provisioning activation: completed=%v err=%v", activated, err)
	}
	afterReplay, err := repository.GetStaffAuthorizationSnapshot(ctx, staffID)
	if err != nil {
		t.Fatalf("read target after activation replay: %v", err)
	}
	if afterReplay.AccountStatus != "inactive" ||
		afterReplay.AuthorizationRevision != afterDeactivation.AuthorizationRevision {
		t.Fatalf("activation replay reversed a later deactivation: before=%+v after=%+v",
			afterDeactivation, afterReplay)
	}

}

func TestPostgreSQLStaffManagementDirectoryRequiresActiveAdministratorAndReturnsAuthOwnedState(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	repository := NewStaffAuthRepository(pool)

	passwordHash, err := auth.HashPassword("StaffDirectoryIntegration-Password-987!")
	if err != nil {
		t.Fatal(err)
	}
	adminEmail := integrationEmail(t)
	adminID, err := repository.ProvisionStaffAccount(ctx, "Admin", adminEmail, passwordHash)
	if err != nil {
		t.Fatalf("provision administrator: %v", err)
	}
	targetEmail := integrationEmail(t)
	targetID, err := repository.ProvisionStaffAccount(ctx, "Target", targetEmail, passwordHash)
	if err != nil {
		t.Fatalf("provision target: %v", err)
	}
	nonAdminID, err := repository.ProvisionStaffAccount(ctx, "Non-admin", integrationEmail(t), passwordHash)
	if err != nil {
		t.Fatalf("provision non-admin: %v", err)
	}

	if _, err := pool.Exec(ctx, "UPDATE auth.staff_auth_accounts SET auth_status = 'active' WHERE staff_id = $1", adminID); err != nil {
		t.Fatalf("activate administrator: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_role_assignments(staff_id, role_id)
		SELECT $1, id FROM auth.staff_roles WHERE role_code = 'administrator'
	`, adminID); err != nil {
		t.Fatalf("assign administrator role: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE auth.staff_auth_accounts
		   SET auth_status = 'active',
		       must_change_password = TRUE,
		       mfa_enabled = TRUE,
		       mfa_secret_ciphertext = $2,
		       mfa_enabled_at = clock_timestamp()
		 WHERE staff_id = $1
	`, targetID, make([]byte, 64)); err != nil {
		t.Fatalf("configure target MFA state: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_role_assignments(staff_id, role_id, granted_by_staff_id)
		SELECT $1, id, $2 FROM auth.staff_roles WHERE role_code = 'curator'
	`, targetID, adminID); err != nil {
		t.Fatalf("assign target curator role: %v", err)
	}
	resetAt := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.security_events (
			actor_staff_id, action, entity_type, entity_id, details, occurred_at
		)
		VALUES ($1, 'staff.mfa.reset', 'staff_account', $2::bigint::text,
		        jsonb_build_object('reason', 'integration test reset'), $3)
	`, adminID, targetID, resetAt); err != nil {
		t.Fatalf("insert target MFA reset audit event: %v", err)
	}

	accounts, err := repository.ListStaffManagementAccounts(ctx, adminID)
	if err != nil {
		t.Fatalf("list staff management directory: %v", err)
	}
	var target *domain.StaffManagementAccount
	for i := range accounts {
		if accounts[i].StaffID == targetID {
			target = &accounts[i]
			break
		}
	}
	if target == nil {
		t.Fatalf("target account %d missing from Auth directory: %#v", targetID, accounts)
	}
	if target.Email != targetEmail || target.AccountStatus != "active" ||
		!target.MustChangePassword || !target.MFAEnabled ||
		target.CreatedAt.IsZero() ||
		target.MFALastResetAt == nil || !target.MFALastResetAt.Equal(resetAt) ||
		target.MFALastResetBy != adminEmail ||
		len(target.Roles) != 1 || target.Roles[0] != "curator" {
		t.Fatalf("Auth directory returned inaccurate target security state: %#v", target)
	}
	if _, err := repository.ListStaffManagementAccounts(ctx, nonAdminID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("inactive non-admin directory access error = %v, want forbidden", err)
	}
	if _, err := repository.ListStaffManagementAccounts(ctx, targetID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("active curator directory access error = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx,
		"UPDATE auth.staff_auth_accounts SET auth_status = 'inactive' WHERE staff_id = $1", adminID); err != nil {
		t.Fatalf("deactivate administrator fixture: %v", err)
	}
	if _, err := repository.ListStaffManagementAccounts(ctx, adminID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("deactivated administrator directory access error = %v, want forbidden", err)
	}
}
