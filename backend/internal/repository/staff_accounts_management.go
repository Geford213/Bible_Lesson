package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
)

// CreateStaffAccount создаёт аккаунт и назначение роли атомарно. Открытый пароль не попадает в БД.
func (r *StaffManagementRepository) CreateStaffAccount(ctx context.Context, actorID int64, displayName, email, passwordHash, roleCode string) (domain.StaffAccountSummary, error) {
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	if actorID <= 0 || displayName == "" || len(displayName) > 200 ||
		email == "" || len(email) > 254 || passwordHash == "" ||
		(roleCode != "administrator" && roleCode != "curator") {
		return domain.StaffAccountSummary{}, ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("начать создание сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var administratorRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&administratorRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.StaffAccountSummary{}, ErrInvalidState
		}
		return domain.StaffAccountSummary{}, mapDatabaseError("заблокировать роль администратора при создании сотрудника", err)
	}
	var actorIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_role_assignments assignment
			JOIN staff_accounts actor ON actor.id = assignment.staff_id
			WHERE assignment.staff_id = $1 AND assignment.role_id = $2
			  AND assignment.revoked_at IS NULL AND actor.account_status = 'active'
		)
	`, actorID, administratorRoleID).Scan(&actorIsAdmin); err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("проверить право создания сотрудника", err)
	}
	if !actorIsAdmin {
		return domain.StaffAccountSummary{}, ErrInvalidState
	}

	var roleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = $1", roleCode).Scan(&roleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.StaffAccountSummary{}, ErrInvalidInput
		}
		return domain.StaffAccountSummary{}, mapDatabaseError("найти роль нового сотрудника", err)
	}
	var account domain.StaffAccountSummary
	err = tx.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, password_hash, account_status, must_change_password)
		VALUES ($1, $2, $3, 'active', TRUE)
		RETURNING id, display_name, email, account_status, must_change_password, created_at
	`, displayName, email, passwordHash).Scan(
		&account.ID, &account.DisplayName, &account.Email,
		&account.AccountStatus, &account.MustChangePassword, &account.CreatedAt,
	)
	if err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("создать учётную запись сотрудника", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id)
		VALUES ($1, $2, $3)
	`, account.ID, roleID, actorID); err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("назначить роль новому сотруднику", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.account.create', 'staff_account', $2,
		        jsonb_build_object('role_code', $3::text, 'email', $4::text, 'must_change_password', TRUE))
	`, actorID, account.ID, roleCode, email); err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("записать аудит создания сотрудника", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("зафиксировать создание сотрудника", err)
	}
	account.Roles = []string{roleCode}
	return account, nil
}

func (r *StaffManagementRepository) SetStaffAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if actorID <= 0 || targetID <= 0 || actorID == targetID || (status != "active" && status != "inactive") {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать изменение статуса сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var adminRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidState
		}
		return mapDatabaseError("заблокировать роль администратора при смене статуса", err)
	}
	var actorIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_role_assignments assignment
			JOIN staff_accounts actor ON actor.id = assignment.staff_id
			WHERE assignment.staff_id = $1 AND assignment.role_id = $2
			  AND assignment.revoked_at IS NULL AND actor.account_status = 'active'
		)
	`, actorID, adminRoleID).Scan(&actorIsAdmin); err != nil {
		return mapDatabaseError("проверить право изменения статуса сотрудника", err)
	}
	if !actorIsAdmin {
		return ErrInvalidState
	}

	var oldStatus string
	if err := tx.QueryRow(ctx, "SELECT account_status FROM staff_accounts WHERE id = $1 FOR UPDATE", targetID).Scan(&oldStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("получить статус сотрудника", err)
	}
	if oldStatus == status {
		return nil
	}

	var targetIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_role_assignments assignment
			WHERE assignment.staff_id = $1 AND assignment.role_id = $2 AND assignment.revoked_at IS NULL
		)
	`, targetID, adminRoleID).Scan(&targetIsAdmin); err != nil {
		return mapDatabaseError("проверить роль деактивируемого сотрудника", err)
	}
	if targetIsAdmin && oldStatus == "active" && status == "inactive" {
		var activeAdmins int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM staff_role_assignments assignment
			JOIN staff_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1 AND assignment.revoked_at IS NULL AND account.account_status = 'active'
		`, adminRoleID).Scan(&activeAdmins); err != nil {
			return mapDatabaseError("проверить оставшихся администраторов", err)
		}
		if activeAdmins <= 1 {
			return ErrInvalidState
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE staff_accounts
		SET account_status = $2,
		    auth_version = auth_version + 1,
		    mfa_challenge_last_issued_at = NULL,
		    updated_at = now()
		WHERE id = $1`, targetID, status); err != nil {
		return mapDatabaseError("обновить статус сотрудника", err)
	}
	var cancelledRotations int64
	if status != "active" {
		if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", targetID); err != nil {
			return mapDatabaseError("инвалидировать MFA challenges после деактивации сотрудника", err)
		}
		cancelledRotations, err = cancelPendingStaffMFADeviceRotationsTx(ctx, tx, targetID)
		if err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", targetID); err != nil {
		return mapDatabaseError("отозвать сессии после смены статуса сотрудника", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.account.status_change', 'staff_account', $2,
		        jsonb_build_object('from', $3::text, 'to', $4::text, 'sessions_revoked', TRUE,
			'pending_mfa_rotations_cancelled', $5::bigint))
	`, actorID, targetID, oldStatus, status, cancelledRotations); err != nil {
		return mapDatabaseError("записать аудит изменения статуса сотрудника", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать статус сотрудника", err)
	}
	return nil
}
