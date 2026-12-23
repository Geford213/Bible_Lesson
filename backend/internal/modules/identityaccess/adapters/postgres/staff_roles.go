package postgres

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffRoles owns transactional role assignment persistence inside Identity &
// Access, including last-administrator protection, access-version changes,
// session invalidation and audit writes.
type StaffRoles struct {
	pool *pgxpool.Pool
}

func NewStaffRoles(pool *pgxpool.Pool) *StaffRoles {
	return &StaffRoles{pool: pool}
}

var _ ports.StaffRoleRepository = (*StaffRoles)(nil)

func (r *StaffRoles) AssignStaffRole(ctx context.Context, change domain.StaffRoleChange) error {
	if r == nil || r.pool == nil || !change.ActorID.Valid() || !change.TargetID.Valid() ||
		change.ActorID == change.TargetID ||
		(change.Role != domain.StaffRoleAdministrator && change.Role != domain.StaffRoleCurator) {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	adminRoleID, err := lockAdministratorRoleTx(ctx, tx)
	if err != nil {
		return err
	}
	if err := requireActiveAdministratorTx(ctx, tx, change.ActorID, adminRoleID); err != nil {
		return err
	}
	roleID := adminRoleID
	if change.Role != domain.StaffRoleAdministrator {
		if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = $1", string(change.Role)).Scan(&roleID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrInvalidInput
			}
			return mapIdentityDBError(err)
		}
	}
	var targetStatus string
	if err := tx.QueryRow(ctx, "SELECT account_status FROM staff_accounts WHERE id = $1 FOR UPDATE", int64(change.TargetID)).Scan(&targetStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapIdentityDBError(err)
	}
	if targetStatus != string(domain.AccountStatusActive) {
		return domain.ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id)
		VALUES ($1, $2, $3)
	`, int64(change.TargetID), roleID, int64(change.ActorID)); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.role.assign', 'staff_account', $2,
		        jsonb_build_object('role_code', $3::text))
	`, int64(change.ActorID), int64(change.TargetID), string(change.Role)); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET auth_version = auth_version + 1, mfa_challenge_last_issued_at = NULL, updated_at = now()
		WHERE id = $1 AND account_status = 'active'
	`, int64(change.TargetID)); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", int64(change.TargetID)); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", int64(change.TargetID)); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func (r *StaffRoles) RevokeStaffRole(ctx context.Context, change domain.StaffRoleChange) error {
	if r == nil || r.pool == nil || !change.ActorID.Valid() || !change.TargetID.Valid() ||
		change.ActorID == change.TargetID ||
		(change.Role != domain.StaffRoleAdministrator && change.Role != domain.StaffRoleCurator) {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	adminRoleID, err := lockAdministratorRoleTx(ctx, tx)
	if err != nil {
		return err
	}
	if err := requireActiveAdministratorTx(ctx, tx, change.ActorID, adminRoleID); err != nil {
		return err
	}
	roleID := adminRoleID
	if change.Role != domain.StaffRoleAdministrator {
		if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = $1", string(change.Role)).Scan(&roleID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrInvalidInput
			}
			return mapIdentityDBError(err)
		}
	}
	var targetStatus string
	if err := tx.QueryRow(ctx, "SELECT account_status FROM staff_accounts WHERE id = $1 FOR UPDATE", int64(change.TargetID)).Scan(&targetStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapIdentityDBError(err)
	}
	if targetStatus != string(domain.AccountStatusActive) {
		return domain.ErrInvalidState
	}
	var assignmentID int64
	if err := tx.QueryRow(ctx, `
		SELECT id FROM staff_role_assignments
		WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL
		FOR UPDATE
	`, int64(change.TargetID), roleID).Scan(&assignmentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapIdentityDBError(err)
	}
	if change.Role == domain.StaffRoleAdministrator {
		var activeAdmins int
		if err := tx.QueryRow(ctx, `
			SELECT count(*)
			FROM staff_role_assignments assignment
			JOIN staff_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1 AND assignment.revoked_at IS NULL
			  AND account.account_status = 'active'
		`, adminRoleID).Scan(&activeAdmins); err != nil {
			return mapIdentityDBError(err)
		}
		if activeAdmins <= 1 {
			return domain.ErrInvalidState
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE staff_role_assignments SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL", assignmentID); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.role.revoke', 'staff_account', $2,
		        jsonb_build_object('role_code', $3::text))
	`, int64(change.ActorID), int64(change.TargetID), string(change.Role)); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET auth_version = auth_version + 1, mfa_challenge_last_issued_at = NULL, updated_at = now()
		WHERE id = $1 AND account_status = 'active'
	`, int64(change.TargetID)); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", int64(change.TargetID)); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", int64(change.TargetID)); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}
