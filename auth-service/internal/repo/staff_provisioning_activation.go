package repo

import (
	"context"
	"errors"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5"
)

// ActivateStaffAccountForProvisioning makes the create-saga activation a
// durable Auth-owned command. The activation marker and account status change
// commit in the same transaction, so replay can never undo a later deactivation.
func (r *StaffAuthRepository) ActivateStaffAccountForProvisioning(
	ctx context.Context,
	actorID, targetID int64,
	idempotencyKeyHash []byte,
) (bool, error) {
	if r == nil || r.pool == nil || actorID <= 0 || targetID <= 0 ||
		actorID == targetID || len(idempotencyKeyHash) != 32 {
		return false, domain.ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, mapDatabaseError("begin staff provisioning activation", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return false, err
	}

	var authorizedActorID int64
	actorErr := tx.QueryRow(ctx, `
		SELECT actor.staff_id
		  FROM auth.staff_auth_accounts actor
		  JOIN auth.staff_role_assignments assignment
		    ON assignment.staff_id = actor.staff_id AND assignment.revoked_at IS NULL
		  JOIN auth.staff_roles role ON role.id = assignment.role_id
		 WHERE actor.staff_id = $1 AND actor.auth_status = 'active'
		   AND role.role_code = 'administrator'
		 FOR UPDATE OF actor, assignment
	`, actorID).Scan(&authorizedActorID)
	if errors.Is(actorErr, pgx.ErrNoRows) {
		return false, domain.ErrForbidden
	}
	if actorErr != nil {
		return false, mapDatabaseError("authorize staff provisioning activation", actorErr)
	}

	var storedActorID, storedTargetID int64
	var completed bool
	err = tx.QueryRow(ctx, `
		SELECT actor_staff_id, staff_id, activation_completed_at IS NOT NULL
		  FROM auth.staff_provisioning_commands
		 WHERE idempotency_key_hash = $1
		 FOR UPDATE
	`, idempotencyKeyHash).Scan(&storedActorID, &storedTargetID, &completed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, domain.ErrNotFound
	}
	if err != nil {
		return false, mapDatabaseError("read staff provisioning activation command", err)
	}
	if storedActorID != actorID || storedTargetID != targetID {
		return false, domain.ErrConflict
	}
	if completed {
		if err := tx.Commit(ctx); err != nil {
			return false, mapDatabaseError("commit replayed staff provisioning activation", err)
		}
		return true, nil
	}

	var oldStatus string
	if err := tx.QueryRow(ctx, `
		SELECT auth_status FROM auth.staff_auth_accounts
		 WHERE staff_id = $1
		 FOR UPDATE
	`, targetID).Scan(&oldStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, domain.ErrNotFound
		}
		return false, mapDatabaseError("lock staff provisioning activation target", err)
	}
	if oldStatus != "active" {
		var hasActiveRole bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM auth.staff_role_assignments
				 WHERE staff_id = $1 AND revoked_at IS NULL
			)
		`, targetID).Scan(&hasActiveRole); err != nil {
			return false, mapDatabaseError("verify staff role before provisioning activation", err)
		}
		if !hasActiveRole {
			return false, domain.ErrInvalidState
		}

		var revision int64
		if err := tx.QueryRow(ctx, `
			UPDATE auth.staff_auth_accounts
			   SET auth_status = 'active',
			       auth_version = auth_version + 1,
			       authorization_revision = authorization_revision + 1,
			       mfa_challenge_last_issued_at = NULL,
			       updated_at = clock_timestamp()
			 WHERE staff_id = $1
			 RETURNING authorization_revision
		`, targetID).Scan(&revision); err != nil {
			return false, mapDatabaseError("activate provisioned staff account", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM auth.staff_mfa_challenges WHERE staff_id = $1", targetID); err != nil {
			return false, mapDatabaseError("clear MFA challenges during provisioning activation", err)
		}
		cancelledRotations, err := cancelPendingStaffMFADeviceRotationsTx(ctx, tx, targetID)
		if err != nil {
			return false, err
		}
		sessionTag, err := tx.Exec(ctx,
			"UPDATE auth.staff_sessions SET revoked_at = clock_timestamp() WHERE staff_id = $1 AND revoked_at IS NULL",
			targetID,
		)
		if err != nil {
			return false, mapDatabaseError("revoke existing sessions during provisioning activation", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'staff.account.status_change', 'staff_account', $2::bigint::text,
			        jsonb_build_object('from', $3::text, 'to', 'active',
			                           'sessions_revoked', $4::bigint,
			                           'pending_mfa_rotations_cancelled', $5::bigint))
		`, actorID, targetID, oldStatus, sessionTag.RowsAffected(), cancelledRotations); err != nil {
			return false, mapDatabaseError("audit staff provisioning activation status change", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'staff.authorization.changed', 'staff_account', $2::bigint::text,
			        jsonb_build_object('account_status', 'active',
			                           'authorization_revision', $3::bigint))
		`, actorID, targetID, revision); err != nil {
			return false, mapDatabaseError("audit staff provisioning authorization activation", err)
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE auth.staff_provisioning_commands
		   SET activation_completed_at = clock_timestamp()
		 WHERE idempotency_key_hash = $1
		   AND actor_staff_id = $2
		   AND staff_id = $3
		   AND activation_completed_at IS NULL
	`, idempotencyKeyHash, actorID, targetID); err != nil {
		return false, mapDatabaseError("complete staff provisioning activation command", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, mapDatabaseError("commit staff provisioning activation", err)
	}
	return true, nil
}
