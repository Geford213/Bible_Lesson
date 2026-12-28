package repository

import (
	"context"
	"errors"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
)

// ActivateProvisionedStaffAccount atomically assigns the first business role
// and changes the Auth-created inactive account to active. Failed assignment
// leaves the credential record inactive and unable to authenticate.
func (r *StaffManagementRepository) ActivateProvisionedStaffAccount(
	ctx context.Context,
	actorID, targetID int64,
	roleCode string,
) (models.StaffAccountSummary, error) {
	if r == nil || r.pool == nil || actorID <= 0 || targetID <= 0 || actorID == targetID ||
		(roleCode != "administrator" && roleCode != "curator") {
		return models.StaffAccountSummary{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return models.StaffAccountSummary{}, mapDatabaseError("begin staff account activation", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var administratorRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM "user".staff_roles WHERE role_code = 'administrator' FOR UPDATE").Scan(&administratorRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return models.StaffAccountSummary{}, ErrInvalidState }
		return models.StaffAccountSummary{}, mapDatabaseError("lock administrator role for new staff activation", err)
	}
	if err := requireActiveRoleTx(ctx, tx, actorID, "administrator"); err != nil {
		return models.StaffAccountSummary{}, err
	}
	var account models.StaffAccountSummary
	var status string
	err = tx.QueryRow(ctx, `
		SELECT id, display_name, email, account_status, must_change_password, created_at, mfa_enabled
		FROM "user".staff_accounts WHERE id = $1 FOR UPDATE
	`, targetID).Scan(
		&account.ID, &account.DisplayName, &account.Email, &status,
		&account.MustChangePassword, &account.CreatedAt, &account.MFAEnabled,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.StaffAccountSummary{}, ErrNotFound
	}
	if err != nil {
		return models.StaffAccountSummary{}, mapDatabaseError("lock provisioned staff account", err)
	}
	if status != "inactive" {
		return models.StaffAccountSummary{}, ErrInvalidState
	}
	var roleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM "user".staff_roles WHERE role_code = $1", roleCode).Scan(&roleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return models.StaffAccountSummary{}, ErrInvalidInput }
		return models.StaffAccountSummary{}, mapDatabaseError("resolve first staff role", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".staff_role_assignments(staff_id, role_id, granted_by_staff_id)
		VALUES($1, $2, $3)
	`, targetID, roleID, actorID); err != nil {
		return models.StaffAccountSummary{}, mapDatabaseError("assign first role to provisioned staff account", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE "user".staff_accounts
		SET account_status = 'active', updated_at = now()
		WHERE id = $1 AND account_status = 'inactive'
	`, targetID)
	if err != nil {
		return models.StaffAccountSummary{}, mapDatabaseError("activate provisioned staff account", err)
	}
	if tag.RowsAffected() != 1 {
		return models.StaffAccountSummary{}, ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events(actor_staff_id, action, entity_type, entity_id, details)
		VALUES($1, 'staff.account.create', 'staff_account', $2,
		       jsonb_build_object('role_code', $3::text, 'email', $4::text, 'must_change_password', TRUE))
	`, actorID, targetID, roleCode, account.Email); err != nil {
		return models.StaffAccountSummary{}, mapDatabaseError("audit new staff activation", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return models.StaffAccountSummary{}, mapDatabaseError("commit provisioned staff activation", err)
	}
	account.AccountStatus = "active"
	account.Roles = []string{roleCode}
	return account, nil
}
