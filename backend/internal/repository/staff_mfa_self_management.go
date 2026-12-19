package repository

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StaffAuthRepository) GetStaffMFAStatus(ctx context.Context, staffID int64) (domain.StaffMFAStatus, error) {
	if staffID <= 0 {
		return domain.StaffMFAStatus{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.StaffMFAStatus{}, mapDatabaseError("начать чтение статуса MFA", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status domain.StaffMFAStatus
	var configuredAt, rotatedAt, rotationExpiresAt pgtype.Timestamptz
	var rotationID pgtype.Int8
	err = tx.QueryRow(ctx, `
		SELECT account.mfa_enabled,
		       (account.mfa_enabled AND account.mfa_secret_ciphertext IS NOT NULL),
		       account.mfa_enabled_at,
		       (SELECT count(*)::integer FROM staff_mfa_recovery_codes codes WHERE codes.staff_id = account.id),
		       account.mfa_recovery_codes_rotated_at,
		       (SELECT rotation.id
		          FROM staff_mfa_device_rotations rotation
		         WHERE rotation.staff_id = account.id AND rotation.status = 'pending' AND rotation.expires_at > now()
		         ORDER BY rotation.created_at DESC LIMIT 1),
		       (SELECT min(rotation.expires_at)
		          FROM staff_mfa_device_rotations rotation
		         WHERE rotation.staff_id = account.id AND rotation.status = 'pending' AND rotation.expires_at > now())
		FROM staff_accounts account
		WHERE account.id = $1 AND account.account_status = 'active'
	`, staffID).Scan(
		&status.Enabled, &status.DeviceConnected, &configuredAt,
		&status.RecoveryCodesRemaining, &rotatedAt, &rotationID, &rotationExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffMFAStatus{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffMFAStatus{}, mapDatabaseError("прочитать статус MFA сотрудника", err)
	}
	if configuredAt.Valid {
		value := configuredAt.Time
		status.ConfiguredAt = &value
	}
	if rotatedAt.Valid {
		value := rotatedAt.Time
		status.RecoveryCodesLastRotatedAt = &value
	}
	if rotationID.Valid {
		value := rotationID.Int64
		status.DeviceRotationID = &value
	}
	if rotationExpiresAt.Valid {
		value := rotationExpiresAt.Time
		status.DeviceRotationPending = true
		status.DeviceRotationExpiresAt = &value
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffMFAStatus{}, mapDatabaseError("зафиксировать чтение статуса MFA", err)
	}
	return status, nil
}
