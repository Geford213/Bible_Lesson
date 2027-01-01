package repo

import (
	"context"
	"errors"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5"
)

// ListStaffManagementAccounts is an Auth-only query. It returns no credential
// material and authorizes the actor inside Auth, even though User Service is the
// only internal peer permitted to call the transport route.
func (r *StaffAuthRepository) ListStaffManagementAccounts(
	ctx context.Context,
	actorID int64,
) ([]domain.StaffManagementAccount, error) {
	if r == nil || r.pool == nil || actorID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, mapDatabaseError("begin staff management directory read", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return nil, err
	}

	var authorizedActorID int64
	err = tx.QueryRow(ctx, `
		SELECT actor.staff_id
		  FROM auth.staff_auth_accounts actor
		  JOIN auth.staff_role_assignments assignment
		    ON assignment.staff_id = actor.staff_id
		   AND assignment.revoked_at IS NULL
		  JOIN auth.staff_roles role ON role.id = assignment.role_id
		 WHERE actor.staff_id = $1
		   AND actor.auth_status = 'active'
		   AND role.role_code = 'administrator'
		 FOR SHARE OF actor, assignment
	`, actorID).Scan(&authorizedActorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrForbidden
	}
	if err != nil {
		return nil, mapDatabaseError("authorize staff management directory actor", err)
	}

	rows, err := tx.Query(ctx, `
		SELECT account.staff_id,
		       account.login_email,
		       account.auth_status,
		       account.must_change_password,
		       account.mfa_enabled,
		       account.created_at,
		       ARRAY(
		           SELECT DISTINCT role.role_code
		             FROM auth.staff_role_assignments assignment
		             JOIN auth.staff_roles role ON role.id = assignment.role_id
		            WHERE assignment.staff_id = account.staff_id
		              AND assignment.revoked_at IS NULL
		            ORDER BY role.role_code
		       ),
		       last_reset.occurred_at,
		       COALESCE(reset_actor.login_email, '')
		  FROM auth.staff_auth_accounts account
		  LEFT JOIN LATERAL (
		      SELECT event.occurred_at, event.actor_staff_id
		        FROM auth.security_events event
		       WHERE event.action = 'staff.mfa.reset'
		         AND event.entity_type = 'staff_account'
		         AND event.entity_id = account.staff_id::text
		       ORDER BY event.occurred_at DESC, event.event_id DESC
		       LIMIT 1
		  ) last_reset ON TRUE
		  LEFT JOIN auth.staff_auth_accounts reset_actor
		    ON reset_actor.staff_id = last_reset.actor_staff_id
		 ORDER BY account.created_at DESC, account.staff_id DESC
	`)
	if err != nil {
		return nil, mapDatabaseError("query Auth staff management directory", err)
	}
	defer rows.Close()

	accounts := make([]domain.StaffManagementAccount, 0)
	for rows.Next() {
		var account domain.StaffManagementAccount
		if err := rows.Scan(
			&account.StaffID,
			&account.Email,
			&account.AccountStatus,
			&account.MustChangePassword,
			&account.MFAEnabled,
			&account.CreatedAt,
			&account.Roles,
			&account.MFALastResetAt,
			&account.MFALastResetBy,
		); err != nil {
			return nil, mapDatabaseError("scan Auth staff management directory", err)
		}
		if account.Roles == nil {
			account.Roles = []string{}
		}
		accounts = append(accounts, account)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("iterate Auth staff management directory", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapDatabaseError("commit Auth staff management directory read", err)
	}
	return accounts, nil
}
