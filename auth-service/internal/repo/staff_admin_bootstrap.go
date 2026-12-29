package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5"
)

// EnsureBootstrapAdministrator installs the first administrator under the
// same transaction-scoped lock used by normal authorization mutations.
// It never changes an existing account or replaces an existing password.
func (r *StaffAuthRepository) EnsureBootstrapAdministrator(
	ctx context.Context,
	email, passwordHash string,
) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if (email == "") != (passwordHash == "") || len(email) > 254 {
		return false, domain.ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, mapDatabaseError("begin initial administrator bootstrap", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return false, err
	}

	var administratorRoleID int64
	err = tx.QueryRow(ctx, `
		SELECT id
		  FROM auth.staff_roles
		 WHERE role_code = 'administrator'
	`).Scan(&administratorRoleID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("%w: Auth administrator role is not seeded; apply database migrations first", domain.ErrInvalidState)
	}
	if err != nil {
		return false, mapDatabaseError("load administrator role for bootstrap", err)
	}

	// Any historical administrator assignment, including a revoked or inactive
	// account, permanently closes automatic bootstrap. Recovery must be an
	// explicit operator action, never an environment-driven privilege grant.
	var administratorWasAssigned bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			  FROM auth.staff_role_assignments assignment
			  JOIN auth.staff_roles role ON role.id = assignment.role_id
			 WHERE role.role_code = 'administrator'
		)
	`).Scan(&administratorWasAssigned)
	if err != nil {
		return false, mapDatabaseError("check existing administrator assignment", err)
	}
	if administratorWasAssigned {
		if err := tx.Commit(ctx); err != nil {
			return false, mapDatabaseError("commit existing administrator bootstrap check", err)
		}
		return false, nil
	}

	if email == "" || passwordHash == "" {
		return false, fmt.Errorf(
			"%w: no administrator exists; configure INITIAL_ADMIN_EMAIL and INITIAL_ADMIN_PASSWORD for the first startup",
			domain.ErrInvalidState,
		)
	}

	// Do not silently elevate an unrelated pre-existing account if its email
	// happens to match the bootstrap configuration.
	var existingStaffID int64
	err = tx.QueryRow(ctx, `
		SELECT staff_id
		  FROM auth.staff_auth_accounts
		 WHERE lower(login_email) = lower($1)
		 FOR UPDATE
	`, email).Scan(&existingStaffID)
	if err == nil {
		return false, fmt.Errorf(
			"%w: INITIAL_ADMIN_EMAIL already belongs to an account without an administrator assignment",
			domain.ErrConflict,
		)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, mapDatabaseError("check initial administrator email", err)
	}

	var staffID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO auth.staff_auth_accounts (
			login_email, password_hash, auth_status, must_change_password,
			auth_version, authorization_revision, updated_at
		)
		VALUES ($1, $2, 'active', FALSE, 1, 1, clock_timestamp())
		RETURNING staff_id
	`, email, passwordHash).Scan(&staffID)
	if err != nil {
		return false, mapDatabaseError("create initial administrator credentials", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.staff_role_assignments (
			staff_id, role_id, granted_by_staff_id
		)
		VALUES ($1, $2, NULL)
	`, staffID, administratorRoleID); err != nil {
		return false, mapDatabaseError("assign initial administrator role", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (
			actor_staff_id, action, entity_type, entity_id, details
		)
		VALUES (
			NULL,
			'staff.bootstrap.administrator_created',
			'staff_account',
			$1::text,
			jsonb_build_object('bootstrap_source', 'environment')
		)
	`, staffID); err != nil {
		return false, mapDatabaseError("audit initial administrator creation", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return false, mapDatabaseError("commit initial administrator bootstrap", err)
	}
	return true, nil
}
