package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StaffManagementRepository) ResetStaffPassword(ctx context.Context, actorID, targetID int64, passwordHash string) error {
	if actorID <= 0 || targetID <= 0 || actorID == targetID || passwordHash == "" {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать сброс пароля сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var adminRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidState
		}
		return mapDatabaseError("заблокировать роль администратора при сбросе пароля", err)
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
		return mapDatabaseError("проверить право сброса пароля сотрудника", err)
	}
	if !actorIsAdmin {
		return ErrInvalidState
	}
	var targetStatus string
	if err := tx.QueryRow(ctx, "SELECT account_status FROM staff_accounts WHERE id = $1 FOR UPDATE", targetID).Scan(&targetStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("проверить статус сотрудника для сброса пароля", err)
	}
	if targetStatus != "active" {
		return ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `UPDATE staff_accounts
		SET password_hash = $2,
		    must_change_password = TRUE,
		    auth_version = auth_version + 1,
		    mfa_challenge_last_issued_at = NULL,
		    updated_at = now()
		WHERE id = $1`, targetID, passwordHash); err != nil {
		return mapDatabaseError("сохранить новый временный пароль сотрудника", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", targetID); err != nil {
		return mapDatabaseError("инвалидировать MFA challenges после сброса пароля", err)
	}
	cancelledRotations, err := cancelPendingStaffMFADeviceRotationsTx(ctx, tx, targetID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", targetID); err != nil {
		return mapDatabaseError("отозвать сессии после сброса пароля", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.password.reset', 'staff_account', $2, jsonb_build_object('must_change_password', TRUE, 'sessions_revoked', TRUE,
			'pending_mfa_rotations_cancelled', $3::bigint))
	`, actorID, targetID, cancelledRotations); err != nil {
		return mapDatabaseError("записать аудит сброса пароля", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать сброс пароля сотрудника", err)
	}
	return nil
}

func nullableInt64(value pgtype.Int8) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}
