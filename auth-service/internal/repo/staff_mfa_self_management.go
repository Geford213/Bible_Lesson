package repo

import (
	"context"
	"errors"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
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
		       (SELECT count(*)::integer FROM auth.staff_mfa_recovery_codes codes WHERE codes.staff_id = account.id),
		       account.mfa_recovery_codes_rotated_at,
		       (SELECT rotation.id
		          FROM auth.staff_mfa_device_rotations rotation
		         WHERE rotation.staff_id = account.id AND rotation.status = 'pending' AND rotation.expires_at > now()
		         ORDER BY rotation.created_at DESC LIMIT 1),
		       (SELECT min(rotation.expires_at)
		          FROM auth.staff_mfa_device_rotations rotation
		         WHERE rotation.staff_id = account.id AND rotation.status = 'pending' AND rotation.expires_at > now())
		FROM auth.staff_auth_accounts account
		WHERE account.id = $1 AND account.auth_status = 'active'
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

// RecordStaffMFAReauthentication consumes a freshly verified TOTP counter
// and records its verification time using PostgreSQL's clock. last_seen_at is
// used only as an idle-session bound; it is not evidence of fresh MFA.
func (r *StaffAuthRepository) RecordStaffMFAReauthentication(
	ctx context.Context,
	staffID int64,
	sessionTokenHash [32]byte,
	expectedAuthVersion, currentCounter int64,
) error {
	if staffID <= 0 || sessionTokenHash == ([32]byte{}) || expectedAuthVersion <= 0 || currentCounter < 0 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать запись повторной аутентификации администратора", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var authVersion int64
	err = tx.QueryRow(ctx, `
		SELECT auth_version
		FROM auth.staff_auth_accounts
		WHERE id = $1
		  AND auth_status = 'active'
		  AND mfa_enabled = TRUE
		  AND mfa_secret_ciphertext IS NOT NULL
		FOR UPDATE
	`, staffID).Scan(&authVersion)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && authVersion != expectedAuthVersion) {
		return ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("проверить версию учётной записи администратора", err)
	}

	tag, err := tx.Exec(ctx, `
		UPDATE auth.staff_auth_accounts
		SET mfa_last_counter = $3, updated_at = now()
		WHERE id = $1
		  AND auth_version = $2
		  AND auth_status = 'active'
		  AND mfa_enabled = TRUE
		  AND mfa_last_counter < $3
	`, staffID, expectedAuthVersion, currentCounter)
	if err != nil {
		return mapDatabaseError("зафиксировать одноразовый TOTP counter администратора", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}

	tag, err = tx.Exec(ctx, `
		UPDATE auth.staff_sessions
		SET mfa_verified_at = now()
		WHERE staff_id = $1
		  AND token_hash = $2
		  AND revoked_at IS NULL
		  AND expires_at > now()
		  AND mfa_verified_at IS NOT NULL
		  AND last_seen_at > now() - INTERVAL '15 minutes'
	`, staffID, sessionTokenHash[:])
	if err != nil {
		return mapDatabaseError("обновить время повторной MFA-аутентификации администратора", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}

	var freshlyVerified bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM auth.staff_sessions
			WHERE staff_id = $1
			  AND token_hash = $2
			  AND revoked_at IS NULL
			  AND mfa_verified_at > now() - INTERVAL '5 minutes'
		)
	`, staffID, sessionTokenHash[:]).Scan(&freshlyVerified); err != nil {
		return mapDatabaseError("проверить свежесть повторной MFA-аутентификации администратора", err)
	}
	if !freshlyVerified {
		return ErrNotFound
	}

	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать повторную MFA-аутентификацию администратора", err)
	}
	return nil
}

func requireMFAOwnerSessionTx(
	ctx context.Context,
	tx pgx.Tx,
	staffID int64,
	sessionTokenHash [32]byte,
) error {
	var sessionID int64
	err := tx.QueryRow(ctx, `
		SELECT id
		FROM auth.staff_sessions
		WHERE staff_id = $1 AND token_hash = $2
		  AND revoked_at IS NULL AND expires_at > now()
		  AND mfa_verified_at IS NOT NULL
		  AND last_seen_at > now() - INTERVAL '60 minutes'
		FOR UPDATE
	`, staffID, sessionTokenHash[:]).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("проверить текущую MFA-сессию сотрудника", err)
	}
	return nil
}
