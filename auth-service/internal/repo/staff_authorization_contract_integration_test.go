package repo

import (
	"context"
	"crypto/sha256"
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

func TestPostgreSQLUserServiceStaffAuthorizationCommandContract(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	repository := NewStaffAuthRepository(pool)

	passwordHash, err := auth.HashPassword("AuthContractIntegration-Password-987!")
	if err != nil {
		t.Fatal(err)
	}
	adminEmail := integrationEmail(t)
	targetEmail := integrationEmail(t)
	adminID, err := repository.ProvisionStaffAccount(ctx, "Admin", adminEmail, passwordHash)
	if err != nil {
		t.Fatalf("provision admin: %v", err)
	}
	targetID, err := repository.ProvisionStaffAccount(ctx, "Target", targetEmail, passwordHash)
	if err != nil {
		t.Fatalf("provision target: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"UPDATE auth.staff_auth_accounts SET auth_status = 'active' WHERE staff_id = $1", adminID); err != nil {
		t.Fatalf("activate admin: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_role_assignments(staff_id, role_id)
		SELECT $1, id FROM auth.staff_roles WHERE role_code = 'administrator'
	`, adminID); err != nil {
		t.Fatalf("assign administrator role: %v", err)
	}

	key := integrationIdempotencyKey(t)
	requestID := "auth-contract-request-0001"
	correlationID := "auth-contract-correlation-01"
	snapshot, err := repository.GrantStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", key, requestID, correlationID, 1,
	)
	if err != nil {
		t.Fatalf("grant curator through User Service contract: %v", err)
	}
	if snapshot.StaffID != targetID || snapshot.LoginEmail != targetEmail ||
		snapshot.AccountStatus != "inactive" || snapshot.AuthorizationRevision != 2 ||
		snapshot.CommandResultingRevision != 2 || !containsString(snapshot.Roles, "curator") {
		t.Fatalf("unexpected Auth-owned target snapshot: %#v", snapshot)
	}

	var auditRequestID, auditCorrelationID string
	if err := pool.QueryRow(ctx, `
		SELECT request_id, correlation_id
		  FROM auth.security_events
		 WHERE action = 'staff.authorization.changed'
		   AND entity_type = 'staff_account'
		   AND entity_id = $1
		 ORDER BY occurred_at DESC
		 LIMIT 1
	`, fmt.Sprint(targetID)).Scan(&auditRequestID, &auditCorrelationID); err != nil {
		t.Fatalf("read atomic authorization audit metadata: %v", err)
	}
	if auditRequestID != requestID || auditCorrelationID != correlationID {
		t.Fatalf("audit trace metadata mismatch: request=%q correlation=%q",
			auditRequestID, auditCorrelationID)
	}

	replayed, err := repository.GrantStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", key, requestID, correlationID, 1,
	)
	if err != nil || replayed.AuthorizationRevision != 2 ||
		replayed.CommandResultingRevision != 2 || !containsString(replayed.Roles, "curator") {
		t.Fatalf("idempotent grant replay: snapshot=%#v err=%v", replayed, err)
	}

	noOpGrantKey := integrationIdempotencyKey(t)
	noOpGrant, err := repository.GrantStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", noOpGrantKey,
		"request-grant-noop", "correlation-grant-noop", 2,
	)
	if err != nil || noOpGrant.AuthorizationRevision != 2 || noOpGrant.CommandResultingRevision != 2 {
		t.Fatalf("no-op grant must preserve expected revision: snapshot=%#v err=%v", noOpGrant, err)
	}

	revokeKey := integrationIdempotencyKey(t)
	revoked, err := repository.RevokeStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", revokeKey, "request-revoke", "correlation-revoke", 2,
	)
	if err != nil || revoked.AuthorizationRevision != 3 || containsString(revoked.Roles, "curator") {
		t.Fatalf("revoke curator through User Service contract: snapshot=%#v err=%v", revoked, err)
	}

	noOpRevokeKey := integrationIdempotencyKey(t)
	noOpRevoke, err := repository.RevokeStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", noOpRevokeKey,
		"request-revoke-noop", "correlation-revoke-noop", 3,
	)
	if err != nil || noOpRevoke.AuthorizationRevision != 3 || noOpRevoke.CommandResultingRevision != 3 {
		t.Fatalf("no-op revoke must preserve expected revision: snapshot=%#v err=%v", noOpRevoke, err)
	}

	// Replaying the original grant after a later revoke must return the original
	// command result revision (2) while exposing the current target snapshot (3).
	lateReplay, err := repository.GrantStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", key, requestID, correlationID, 1,
	)
	if err != nil || lateReplay.CommandResultingRevision != 2 ||
		lateReplay.AuthorizationRevision != 3 || containsString(lateReplay.Roles, "curator") {
		t.Fatalf("late idempotent grant replay mixed command/current revisions: snapshot=%#v err=%v", lateReplay, err)
	}

	if _, err := repository.RevokeStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", key, "request-conflict", "corr-conflict", 3,
	); !errors.Is(err, ErrConflict) {
		t.Fatalf("reused key for a different operation error=%v, want conflict", err)
	}
	staleKey := integrationIdempotencyKey(t)
	if _, err := repository.GrantStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", staleKey, "request-stale", "corr-stale", 1,
	); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale authorization revision error=%v, want conflict", err)
	}

	// Distinct commands racing on the same target revision must serialize:
	// exactly one grant mutates authorization state; the stale peer conflicts.
	runConcurrentRoleCommands := func(label string, expectedRevision int64, grant bool, keys []string) {
		t.Helper()
		var wait sync.WaitGroup
		results := make(chan error, len(keys))
		for _, commandKey := range keys {
			wait.Add(1)
			go func(commandKey string) {
				defer wait.Done()
				var commandErr error
				if grant {
					_, commandErr = repository.GrantStaffRoleWithMetadata(
						ctx, adminID, targetID, "curator", commandKey,
						"request-"+label+"-"+commandKey[:8], "correlation-"+label+"-"+commandKey[:8],
						expectedRevision,
					)
				} else {
					_, commandErr = repository.RevokeStaffRoleWithMetadata(
						ctx, adminID, targetID, "curator", commandKey,
						"request-"+label+"-"+commandKey[:8], "correlation-"+label+"-"+commandKey[:8],
						expectedRevision,
					)
				}
				results <- commandErr
			}(commandKey)
		}
		wait.Wait()
		close(results)
		successes, conflicts := 0, 0
		for commandErr := range results {
			switch {
			case commandErr == nil:
				successes++
			case errors.Is(commandErr, ErrConflict):
				conflicts++
			default:
				t.Errorf("%s concurrent role command failed unexpectedly: %v", label, commandErr)
			}
		}
		if successes != 1 || conflicts != 1 {
			t.Errorf("%s concurrent commands: successes=%d conflicts=%d, want 1 each", label, successes, conflicts)
		}
	}

	runConcurrentRoleCommands("grant", 3, true, []string{
		integrationIdempotencyKey(t),
		integrationIdempotencyKey(t),
	})
	afterConcurrentGrant, err := repository.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil || afterConcurrentGrant.AuthorizationRevision != 4 ||
		!containsString(afterConcurrentGrant.Roles, "curator") {
		t.Fatalf("target snapshot after concurrent grant: snapshot=%#v err=%v", afterConcurrentGrant, err)
	}

	runConcurrentRoleCommands("revoke", 4, false, []string{
		integrationIdempotencyKey(t),
		integrationIdempotencyKey(t),
	})
	afterConcurrentRevoke, err := repository.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil || afterConcurrentRevoke.AuthorizationRevision != 5 ||
		containsString(afterConcurrentRevoke.Roles, "curator") {
		t.Fatalf("target snapshot after concurrent revoke: snapshot=%#v err=%v", afterConcurrentRevoke, err)
	}

	unauthorizedID, err := repository.ProvisionStaffAccount(ctx, "Non-admin", integrationEmail(t), passwordHash)
	if err != nil {
		t.Fatalf("provision non-admin actor: %v", err)
	}
	if _, err := repository.GrantStaffRoleWithMetadata(
		ctx, unauthorizedID, targetID, "curator",
		integrationIdempotencyKey(t),
		"request-forbidden", "corr-forbidden", 3,
	); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-admin actor error=%v, want ErrForbidden", err)
	}
}


// This test uses an optional owner/admin DSN only to inject an audit-outbox
// failure. The Auth repository itself still runs under auth_runtime and the
// test verifies that role assignment, revision and idempotency all roll back.
func TestPostgreSQLAuthorizationAuditOutboxFailureRollsBackCommand(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	adminDSN := strings.TrimSpace(os.Getenv("AUTH_TEST_DATABASE_ADMIN_URL"))
	if adminDSN == "" {
		t.Skip("AUTH_TEST_DATABASE_ADMIN_URL is not set; audit outbox fault-injection test skipped")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	adminPool, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		t.Fatalf("create test admin PostgreSQL pool: %v", err)
	}
	t.Cleanup(adminPool.Close)

	var canInstallTrigger bool
	if err := adminPool.QueryRow(ctx, `
		SELECT has_schema_privilege(current_user, 'auth', 'CREATE')
		   AND has_table_privilege(current_user, 'auth.audit_outbox', 'TRIGGER')
	`).Scan(&canInstallTrigger); err != nil {
		t.Fatalf("check audit fault-injection privileges: %v", err)
	}
	if !canInstallTrigger {
		t.Skip("AUTH_TEST_DATABASE_ADMIN_URL cannot install the temporary audit trigger")
	}

	repository := NewStaffAuthRepository(pool)
	passwordHash, err := auth.HashPassword("AuthAuditRollback-Password-987!")
	if err != nil {
		t.Fatal(err)
	}
	adminID, err := repository.ProvisionStaffAccount(ctx, "Audit Admin", integrationEmail(t), passwordHash)
	if err != nil {
		t.Fatalf("provision admin: %v", err)
	}
	targetEmail := integrationEmail(t)
	targetID, err := repository.ProvisionStaffAccount(ctx, "Audit Target", targetEmail, passwordHash)
	if err != nil {
		t.Fatalf("provision target: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"UPDATE auth.staff_auth_accounts SET auth_status = 'active' WHERE staff_id = $1", adminID); err != nil {
		t.Fatalf("activate admin: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_role_assignments(staff_id, role_id)
		SELECT $1, id FROM auth.staff_roles WHERE role_code = 'administrator'
	`, adminID); err != nil {
		t.Fatalf("assign administrator role: %v", err)
	}

	const functionName = "auth.test_reject_authorization_audit_outbox"
	const triggerName = "auth_test_reject_authorization_audit_outbox"
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = adminPool.Exec(cleanupCtx, "DROP TRIGGER IF EXISTS "+triggerName+" ON auth.audit_outbox")
		_, _ = adminPool.Exec(cleanupCtx, "DROP FUNCTION IF EXISTS "+functionName+"()")
	})
	if _, err := adminPool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION auth.test_reject_authorization_audit_outbox()
		RETURNS trigger
		LANGUAGE plpgsql
		AS $body$
		BEGIN
			RAISE EXCEPTION 'injected test audit outbox failure';
		END;
		$body$;
	`); err != nil {
		t.Fatalf("install audit failure function: %v", err)
	}
	if _, err := adminPool.Exec(ctx, `
		CREATE TRIGGER auth_test_reject_authorization_audit_outbox
		BEFORE INSERT ON auth.audit_outbox
		FOR EACH ROW EXECUTE FUNCTION auth.test_reject_authorization_audit_outbox()
	`); err != nil {
		t.Fatalf("install audit failure trigger: %v", err)
	}

	idempotencyKey := integrationIdempotencyKey(t)
	_, err = repository.GrantStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", idempotencyKey,
		"request-audit-failure", "correlation-audit-failure", 1,
	)
	if err == nil {
		t.Fatal("grant succeeded despite injected audit outbox failure")
	}

	snapshot, err := repository.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil {
		t.Fatalf("read target after failed transaction: %v", err)
	}
	if snapshot.AuthorizationRevision != 1 || containsString(snapshot.Roles, "curator") {
		t.Fatalf("authorization change was not rolled back: %#v", snapshot)
	}
	commandID, err := authorizationCommandIDForIdempotencyKey(idempotencyKey)
	if err != nil {
		t.Fatal(err)
	}
	var commandCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM auth.authorization_commands WHERE command_id = $1::uuid
	`, commandID).Scan(&commandCount); err != nil {
		t.Fatalf("check idempotency rollback: %v", err)
	}
	if commandCount != 0 {
		t.Fatalf("idempotency result survived failed audit transaction: count=%d", commandCount)
	}
	var auditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM auth.security_events
		 WHERE action = 'staff.authorization.changed'
		   AND entity_type = 'staff_account'
		   AND entity_id = $1
	`, fmt.Sprint(targetID)).Scan(&auditCount); err != nil {
		t.Fatalf("check security event rollback: %v", err)
	}
	if auditCount != 0 {
		t.Fatalf("security audit event survived failed outbox transaction: count=%d", auditCount)
	}
}


func TestPostgreSQLStaffPasswordResetIdempotencyReplaysCommittedCredential(t *testing.T) {
	pool := openAuthPostgresIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	repository := NewStaffAuthRepository(pool)

	initialHash, err := auth.HashPassword("Initial-Password-987!")
	if err != nil { t.Fatal(err) }
	adminID, err := repository.ProvisionStaffAccount(ctx, "Reset Admin", integrationEmail(t), initialHash)
	if err != nil { t.Fatalf("provision admin: %v", err) }
	targetID, err := repository.ProvisionStaffAccount(ctx, "Reset Target", integrationEmail(t), initialHash)
	if err != nil { t.Fatalf("provision target: %v", err) }
	if _, err := pool.Exec(ctx, "UPDATE auth.staff_auth_accounts SET auth_status = 'active' WHERE staff_id = $1", adminID); err != nil {
		t.Fatalf("activate admin: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.staff_role_assignments(staff_id, role_id)
		SELECT $1, id FROM auth.staff_roles WHERE role_code = 'administrator'
	`, adminID); err != nil {
		t.Fatalf("assign administrator role: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE auth.staff_auth_accounts SET auth_status = 'active' WHERE staff_id = $1", targetID); err != nil {
		t.Fatalf("activate target: %v", err)
	}

	firstHash, err := auth.HashPassword("Replay-Stable-Temporary-Password-987!")
	if err != nil { t.Fatal(err) }
	secondHash, err := auth.HashPassword("Replay-Stable-Temporary-Password-987!")
	if err != nil { t.Fatal(err) }
	keyHash := make([]byte, 32)
	fingerprint := make([]byte, 32)
	credentialDigest := sha256.Sum256([]byte(firstHash))
	temporaryDigest := sha256.Sum256([]byte("Replay-Stable-Temporary-Password-987!"))
	for i := range keyHash { keyHash[i] = byte(i + 1); fingerprint[i] = byte(255 - i) }

	if err := repository.ResetStaffPasswordWithIdempotencyKey(ctx, adminID, targetID,
		firstHash, keyHash, fingerprint, credentialDigest[:], temporaryDigest[:]); err != nil {
		t.Fatalf("first password reset: %v", err)
	}
	var versionAfterFirst int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM auth.staff_auth_accounts WHERE staff_id = $1", targetID).Scan(&versionAfterFirst); err != nil {
		t.Fatal(err)
	}
	var auditAfterFirst int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM auth.security_events
		 WHERE actor_staff_id = $1 AND action = 'staff.password.reset' AND entity_id = $2::text
	`, adminID, fmt.Sprint(targetID)).Scan(&auditAfterFirst); err != nil {
		t.Fatal(err)
	}

	// A fresh bcrypt salt produces a different hash on retry. Auth must return
	// the original command result without installing that new hash or repeating
	// session/MFA invalidation and audit side effects.
	secondCredentialDigest := sha256.Sum256([]byte(secondHash))
	if err := repository.ResetStaffPasswordWithIdempotencyKey(ctx, adminID, targetID,
		secondHash, keyHash, fingerprint, secondCredentialDigest[:], temporaryDigest[:]); err != nil {
		t.Fatalf("replay committed password reset: %v", err)
	}
	var versionAfterReplay int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM auth.staff_auth_accounts WHERE staff_id = $1", targetID).Scan(&versionAfterReplay); err != nil {
		t.Fatal(err)
	}
	var auditAfterReplay int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM auth.security_events
		 WHERE actor_staff_id = $1 AND action = 'staff.password.reset' AND entity_id = $2::text
	`, adminID, fmt.Sprint(targetID)).Scan(&auditAfterReplay); err != nil {
		t.Fatal(err)
	}
	if versionAfterReplay != versionAfterFirst || auditAfterReplay != auditAfterFirst || auditAfterFirst != 1 {
		t.Fatalf("replay repeated side effects: auth_version %d -> %d, audit rows %d -> %d",
			versionAfterFirst, versionAfterReplay, auditAfterFirst, auditAfterReplay)
	}

	otherFingerprint := append([]byte(nil), fingerprint...)
	otherFingerprint[0]++
	if err := repository.ResetStaffPasswordWithIdempotencyKey(ctx, adminID, targetID,
		secondHash, keyHash, otherFingerprint, secondCredentialDigest[:], temporaryDigest[:]); !errors.Is(err, ErrConflict) {
		t.Fatalf("reusing reset key with another fingerprint error=%v, want conflict", err)
	}
}
