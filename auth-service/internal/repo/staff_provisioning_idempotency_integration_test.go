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
	roleCommandKey := "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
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
