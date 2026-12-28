package repo

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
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

	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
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
		!containsString(snapshot.Roles, "curator") {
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
	if err != nil || replayed.AuthorizationRevision != 2 || !containsString(replayed.Roles, "curator") {
		t.Fatalf("idempotent grant replay: snapshot=%#v err=%v", replayed, err)
	}

	revokeKey := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	revoked, err := repository.RevokeStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", revokeKey, "request-revoke", "correlation-revoke", 2,
	)
	if err != nil || revoked.AuthorizationRevision != 3 || containsString(revoked.Roles, "curator") {
		t.Fatalf("revoke curator through User Service contract: snapshot=%#v err=%v", revoked, err)
	}

	if _, err := repository.RevokeStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", key, "request-conflict", "corr-conflict", 3,
	); !errors.Is(err, ErrConflict) {
		t.Fatalf("reused key for a different operation error=%v, want conflict", err)
	}
	staleKey := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := repository.GrantStaffRoleWithMetadata(
		ctx, adminID, targetID, "curator", staleKey, "request-stale", "corr-stale", 1,
	); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale authorization revision error=%v, want conflict", err)
	}

	unauthorizedID, err := repository.ProvisionStaffAccount(ctx, "Non-admin", integrationEmail(t), passwordHash)
	if err != nil {
		t.Fatalf("provision non-admin actor: %v", err)
	}
	if _, err := repository.GrantStaffRoleWithMetadata(
		ctx, unauthorizedID, targetID, "curator",
		"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		"request-forbidden", "corr-forbidden", 3,
	); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-admin actor error=%v, want ErrForbidden", err)
	}
}
