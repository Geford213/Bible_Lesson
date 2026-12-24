package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestStaffRoleAssignmentsAreAuditedAndDuplicateGrantConflicts(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("staff-role-%d", time.Now().UnixNano())
	var actorID, targetID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status)
		VALUES ('Role administrator', $1, 'active')
		RETURNING id
	`, suffix+"-admin@example.test").Scan(&actorID); err != nil {
		t.Fatalf("create administrator account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status)
		VALUES ('Role target', $1, 'active')
		RETURNING id
	`, suffix+"-target@example.test").Scan(&targetID); err != nil {
		t.Fatalf("create target account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, `
			DELETE FROM audit_events
			WHERE entity_type = 'staff_account' AND entity_id IN ($1, $2)
		`, actorID, targetID); err != nil {
			t.Errorf("cleanup role audit events: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id IN ($1, $2)", actorID, targetID); err != nil {
			t.Errorf("cleanup role assignments: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id IN ($1, $2)", actorID, targetID); err != nil {
			t.Errorf("cleanup staff accounts: %v", err)
		}
	})

	var administratorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&administratorRoleID); err != nil {
		t.Fatalf("read administrator role: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id)
		VALUES ($1, $2, $1)
	`, actorID, administratorRoleID); err != nil {
		t.Fatalf("assign administrator role to test actor: %v", err)
	}

	repo := newIdentityStaffRolesRepository(pool)
	if err := repo.AssignStaffRole(ctx, actorID, targetID, "curator"); err != nil {
		t.Fatalf("assign curator role: %v", err)
	}
	if err := repo.AssignStaffRole(ctx, actorID, targetID, "curator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate active role error = %v, want ErrConflict", err)
	}

	var activeAssignmentCount, grantAuditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM staff_role_assignments
		WHERE staff_id = $1 AND revoked_at IS NULL
		  AND role_id = (SELECT id FROM staff_roles WHERE role_code = 'curator')
	`, targetID).Scan(&activeAssignmentCount); err != nil {
		t.Fatalf("count active curator assignments: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE actor_staff_id = $1 AND entity_type = 'staff_account'
		  AND entity_id = $2 AND action = 'staff.role.assign'
		  AND details->>'role_code' = 'curator'
	`, actorID, targetID).Scan(&grantAuditCount); err != nil {
		t.Fatalf("count role grant audit events: %v", err)
	}
	if activeAssignmentCount != 1 || grantAuditCount != 1 {
		t.Fatalf("active assignments/audit grants = %d/%d, want 1/1", activeAssignmentCount, grantAuditCount)
	}

	if err := repo.RevokeStaffRole(ctx, actorID, targetID, "curator"); err != nil {
		t.Fatalf("revoke curator role: %v", err)
	}
	if err := repo.RevokeStaffRole(ctx, actorID, targetID, "curator"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke already revoked role error = %v, want ErrNotFound", err)
	}
	var revokedAtCount, revokeAuditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM staff_role_assignments
		WHERE staff_id = $1 AND revoked_at IS NOT NULL
		  AND role_id = (SELECT id FROM staff_roles WHERE role_code = 'curator')
	`, targetID).Scan(&revokedAtCount); err != nil {
		t.Fatalf("count revoked curator assignments: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE actor_staff_id = $1 AND entity_type = 'staff_account'
		  AND entity_id = $2 AND action = 'staff.role.revoke'
		  AND details->>'role_code' = 'curator'
	`, actorID, targetID).Scan(&revokeAuditCount); err != nil {
		t.Fatalf("count role revoke audit events: %v", err)
	}
	if revokedAtCount != 1 || revokeAuditCount != 1 {
		t.Fatalf("revoked assignments/audit revokes = %d/%d, want 1/1", revokedAtCount, revokeAuditCount)
	}
}

func TestInactiveAdministratorCannotChangeStaffRoles(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("inactive-role-admin-%d", time.Now().UnixNano())
	var actorID, targetID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status)
		VALUES ('Inactive role admin', $1, 'active') RETURNING id
	`, suffix+"-admin@example.test").Scan(&actorID); err != nil {
		t.Fatalf("create admin account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status)
		VALUES ('Role target', $1, 'active') RETURNING id
	`, suffix+"-target@example.test").Scan(&targetID); err != nil {
		t.Fatalf("create target account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM audit_events WHERE entity_type = 'staff_account' AND entity_id IN ($1, $2)", actorID, targetID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id IN ($1, $2)", actorID, targetID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id IN ($1, $2)", actorID, targetID)
	})

	var adminRoleID, curatorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code='administrator'").Scan(&adminRoleID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code='curator'").Scan(&curatorRoleID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO staff_role_assignments (staff_id, role_id) VALUES ($1, $2)", actorID, adminRoleID); err != nil {
		t.Fatalf("grant actor administrator role: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO staff_role_assignments (staff_id, role_id) VALUES ($1, $2)", targetID, curatorRoleID); err != nil {
		t.Fatalf("grant target curator role: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE staff_accounts SET account_status='inactive' WHERE id=$1", actorID); err != nil {
		t.Fatalf("deactivate role administrator: %v", err)
	}

	repo := newIdentityStaffRolesRepository(pool)
	if err := repo.AssignStaffRole(ctx, actorID, targetID, "administrator"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("inactive administrator role grant error = %v, want ErrInvalidState", err)
	}
	if err := repo.RevokeStaffRole(ctx, actorID, targetID, "curator"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("inactive administrator role revoke error = %v, want ErrInvalidState", err)
	}

	var targetIsCurator, targetIsAdmin bool
	if err := pool.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM staff_role_assignments WHERE staff_id=$1 AND role_id=$2 AND revoked_at IS NULL),
			EXISTS (SELECT 1 FROM staff_role_assignments WHERE staff_id=$1 AND role_id=$3 AND revoked_at IS NULL)
	`, targetID, curatorRoleID, adminRoleID).Scan(&targetIsCurator, &targetIsAdmin); err != nil {
		t.Fatalf("verify target roles were unchanged: %v", err)
	}
	if !targetIsCurator || targetIsAdmin {
		t.Fatalf("inactive actor changed target's roles: curator=%v administrator=%v", targetIsCurator, targetIsAdmin)
	}
}

func TestRoleChangesInvalidateStaffSessionsAndAuthVersion(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("role-version-%d", time.Now().UnixNano())
	var actorID, targetID int64
	if err := pool.QueryRow(ctx,
		"INSERT INTO staff_accounts (display_name, email, account_status) VALUES ('Role version administrator', $1, 'active') RETURNING id",
		suffix+"-admin@example.test",
	).Scan(&actorID); err != nil {
		t.Fatalf("create actor account: %v", err)
	}
	if err := pool.QueryRow(ctx,
		"INSERT INTO staff_accounts (display_name, email, account_status) VALUES ('Role version target', $1, 'active') RETURNING id",
		suffix+"-target@example.test",
	).Scan(&targetID); err != nil {
		t.Fatalf("create target account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM audit_events WHERE entity_type = 'staff_account' AND entity_id IN ($1, $2)", actorID, targetID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id IN ($1, $2)", actorID, targetID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id IN ($1, $2)", actorID, targetID)
	})

	var administratorRoleID, curatorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&administratorRoleID); err != nil {
		t.Fatalf("read administrator role: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'curator'").Scan(&curatorRoleID); err != nil {
		t.Fatalf("read curator role: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO staff_role_assignments (staff_id, role_id) VALUES ($1, $2)", actorID, administratorRoleID); err != nil {
		t.Fatalf("assign actor administrator role: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO staff_role_assignments (staff_id, role_id) VALUES ($1, $2)", targetID, curatorRoleID); err != nil {
		t.Fatalf("assign target curator role: %v", err)
	}

	insertSession := func(tokenMarker, csrfMarker byte) error {
		var tokenHash, csrfHash [32]byte
		tokenHash[0], csrfHash[0] = tokenMarker, csrfMarker
		_, err := pool.Exec(ctx,
			"INSERT INTO staff_sessions (staff_id, token_hash, csrf_token_hash, expires_at, mfa_verified_at) VALUES ($1, $2, $3, now() + INTERVAL '1 hour', now())",
			targetID, tokenHash[:], csrfHash[:],
		)
		return err
	}
	tokenHash := func(marker byte) []byte {
		var hash [32]byte
		hash[0] = marker
		return hash[:]
	}
	var initialAuthVersion int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", targetID).Scan(&initialAuthVersion); err != nil {
		t.Fatalf("read initial auth_version: %v", err)
	}
	if err := insertSession(1, 2); err != nil {
		t.Fatalf("create session before role assignment: %v", err)
	}

	repo := newIdentityStaffRolesRepository(pool)
	if err := repo.AssignStaffRole(ctx, actorID, targetID, "administrator"); err != nil {
		t.Fatalf("assign administrator role: %v", err)
	}
	var versionAfterGrant int64
	var oldSessionRevoked bool
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", targetID).Scan(&versionAfterGrant); err != nil {
		t.Fatalf("read auth_version after role assignment: %v", err)
	}
	if err := pool.QueryRow(ctx,
		"SELECT revoked_at IS NOT NULL FROM staff_sessions WHERE staff_id = $1 AND token_hash = $2",
		targetID, tokenHash(1),
	).Scan(&oldSessionRevoked); err != nil {
		t.Fatalf("read session state after role assignment: %v", err)
	}
	if versionAfterGrant != initialAuthVersion+1 || !oldSessionRevoked {
		t.Fatalf("role grant auth_version/session revocation = %d/%v, want %d/true",
			versionAfterGrant, oldSessionRevoked, initialAuthVersion+1)
	}

	if err := insertSession(3, 4); err != nil {
		t.Fatalf("create session before role revocation: %v", err)
	}
	if err := repo.RevokeStaffRole(ctx, actorID, targetID, "administrator"); err != nil {
		t.Fatalf("revoke administrator role: %v", err)
	}
	var versionAfterRevoke int64
	var newSessionRevoked bool
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", targetID).Scan(&versionAfterRevoke); err != nil {
		t.Fatalf("read auth_version after role revocation: %v", err)
	}
	if err := pool.QueryRow(ctx,
		"SELECT revoked_at IS NOT NULL FROM staff_sessions WHERE staff_id = $1 AND token_hash = $2",
		targetID, tokenHash(3),
	).Scan(&newSessionRevoked); err != nil {
		t.Fatalf("read session state after role revocation: %v", err)
	}
	if versionAfterRevoke != versionAfterGrant+1 || !newSessionRevoked {
		t.Fatalf("role revoke auth_version/session revocation = %d/%v, want %d/true",
			versionAfterRevoke, newSessionRevoked, versionAfterGrant+1)
	}
}

func TestConcurrentAdministratorRevocationPreservesLastAdmin(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("concurrent-admin-revoke-%d", time.Now().UnixNano())
	var firstID, secondID int64
	if err := pool.QueryRow(ctx,
		"INSERT INTO staff_accounts (display_name, email, account_status) VALUES ('First administrator', $1, 'active') RETURNING id",
		suffix+"-first@example.test",
	).Scan(&firstID); err != nil {
		t.Fatalf("create first administrator: %v", err)
	}
	if err := pool.QueryRow(ctx,
		"INSERT INTO staff_accounts (display_name, email, account_status) VALUES ('Second administrator', $1, 'active') RETURNING id",
		suffix+"-second@example.test",
	).Scan(&secondID); err != nil {
		t.Fatalf("create second administrator: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM audit_events WHERE entity_type = 'staff_account' AND entity_id IN ($1, $2)", firstID, secondID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id IN ($1, $2)", firstID, secondID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id IN ($1, $2)", firstID, secondID)
	})

	var administratorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&administratorRoleID); err != nil {
		t.Fatalf("read administrator role: %v", err)
	}
	for _, staffID := range []int64{firstID, secondID} {
		if _, err := pool.Exec(ctx,
			"INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id) VALUES ($1, $2, $1)",
			staffID, administratorRoleID,
		); err != nil {
			t.Fatalf("assign administrator role to %d: %v", staffID, err)
		}
	}

	repo := newIdentityStaffRolesRepository(pool)
	results := make(chan error, 2)
	go func() {
		results <- repo.RevokeStaffRole(ctx, firstID, secondID, "administrator")
	}()
	go func() {
		results <- repo.RevokeStaffRole(ctx, secondID, firstID, "administrator")
	}()

	successCount := 0
	deniedCount := 0
	for i := 0; i < 2; i++ {
		err := <-results
		switch {
		case err == nil:
			successCount++
		case errors.Is(err, ErrInvalidState):
			deniedCount++
		default:
			t.Fatalf("concurrent administrator revocation returned unexpected error: %v", err)
		}
	}
	if successCount != 1 || deniedCount != 1 {
		t.Fatalf("successful/denied administrator revocations = %d/%d, want 1/1", successCount, deniedCount)
	}

	var activeAdministrators int
	if err := pool.QueryRow(ctx,
		"SELECT count(*) FROM staff_role_assignments assignment "+
			"JOIN staff_accounts account ON account.id = assignment.staff_id "+
			"WHERE assignment.role_id = $1 AND assignment.revoked_at IS NULL "+
			"AND account.account_status = 'active'",
		administratorRoleID,
	).Scan(&activeAdministrators); err != nil {
		t.Fatalf("count remaining active administrators: %v", err)
	}
	if activeAdministrators != 1 {
		t.Fatalf("active administrator count = %d, want exactly one", activeAdministrators)
	}
}
