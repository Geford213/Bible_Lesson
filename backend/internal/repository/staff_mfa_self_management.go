package repository

import (
	"context"
	"errors"
	"time"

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

func (r *StaffAuthRepository) StartStaffMFADeviceRotation(
	ctx context.Context,
	staffID int64,
	sessionTokenHash [32]byte,
	currentCounter int64,
	pendingCiphertext []byte,
	expiresAt time.Time,
) (int64, error) {
	if staffID <= 0 || sessionTokenHash == ([32]byte{}) || currentCounter < 0 ||
		len(pendingCiphertext) < 48 || expiresAt.IsZero() || !expiresAt.After(time.Now()) {
		return 0, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, mapDatabaseError("начать замену MFA-устройства", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var mfaEnabled bool
	var lastCounter int64
	err = tx.QueryRow(ctx, `
		SELECT mfa_enabled, mfa_last_counter
		FROM staff_accounts
		WHERE id = $1 AND account_status = 'active'
		FOR UPDATE
	`, staffID).Scan(&mfaEnabled, &lastCounter)
	if errors.Is(err, pgx.ErrNoRows) || !mfaEnabled {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, mapDatabaseError("проверить MFA перед заменой устройства", err)
	}
	if err := requireMFAOwnerSessionTx(ctx, tx, staffID, sessionTokenHash); err != nil {
		return 0, err
	}
	if err := expireStaffMFADeviceRotationsTx(ctx, tx, staffID); err != nil {
		return 0, err
	}
	var pending bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_mfa_device_rotations
			WHERE staff_id = $1 AND status = 'pending'
		)
	`, staffID).Scan(&pending); err != nil {
		return 0, mapDatabaseError("проверить текущую замену MFA-устройства", err)
	}
	if pending {
		return 0, domain.ErrConflict
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_last_counter = $2
		WHERE id = $1 AND mfa_enabled = TRUE AND mfa_last_counter < $2
	`, staffID, currentCounter)
	if err != nil {
		return 0, mapDatabaseError("зафиксировать повторную проверку текущего TOTP", err)
	}
	if tag.RowsAffected() != 1 {
		return 0, ErrNotFound
	}

	var rotationID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO staff_mfa_device_rotations (staff_id, pending_secret_ciphertext, expires_at)
		VALUES ($1, $2, $3)
		RETURNING id
	`, staffID, pendingCiphertext, expiresAt).Scan(&rotationID); err != nil {
		return 0, mapDatabaseError("сохранить новый зашифрованный TOTP для замены", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.device_rotation.started', 'staff_account', $1,
			jsonb_build_object('rotation_id', $2::bigint, 'expires_at', $3::timestamptz))
	`, staffID, rotationID, expiresAt); err != nil {
		return 0, mapDatabaseError("записать начало замены MFA-устройства", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapDatabaseError("зафиксировать начало замены MFA-устройства", err)
	}
	return rotationID, nil
}

func (r *StaffAuthRepository) GetStaffMFADeviceRotation(
	ctx context.Context,
	staffID, rotationID int64,
) (domain.StaffMFADeviceRotation, error) {
	if staffID <= 0 || rotationID <= 0 {
		return domain.StaffMFADeviceRotation{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffMFADeviceRotation{}, mapDatabaseError("начать проверку замены MFA-устройства", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := expireStaffMFADeviceRotationsTx(ctx, tx, staffID); err != nil {
		return domain.StaffMFADeviceRotation{}, err
	}
	var rotation domain.StaffMFADeviceRotation
	err = tx.QueryRow(ctx, `
		UPDATE staff_mfa_device_rotations
		SET attempts = attempts + 1
		WHERE id = $1 AND staff_id = $2 AND status = 'pending'
		  AND expires_at > now() AND attempts < 5
		RETURNING id, staff_id, pending_secret_ciphertext, expires_at, attempts
	`, rotationID, staffID).Scan(
		&rotation.ID, &rotation.StaffID, &rotation.PendingSecretCiphertext,
		&rotation.ExpiresAt, &rotation.Attempts,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffMFADeviceRotation{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffMFADeviceRotation{}, mapDatabaseError("получить ожидающую замену MFA-устройства", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffMFADeviceRotation{}, mapDatabaseError("зафиксировать попытку подтверждения MFA-устройства", err)
	}
	return rotation, nil
}

func (r *StaffAuthRepository) CompleteStaffMFADeviceRotation(
	ctx context.Context,
	staffID, rotationID int64,
	sessionTokenHash [32]byte,
	newCounter int64,
	recoveryHashes [][32]byte,
) error {
	if staffID <= 0 || rotationID <= 0 || sessionTokenHash == ([32]byte{}) ||
		newCounter < 0 || len(recoveryHashes) != staffMFARecoveryHashCount {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать подтверждение нового MFA-устройства", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var mfaEnabled bool
	if err := tx.QueryRow(ctx, `
		SELECT mfa_enabled FROM staff_accounts
		WHERE id = $1 AND account_status = 'active'
		FOR UPDATE
	`, staffID).Scan(&mfaEnabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("заблокировать учётную запись при замене MFA-устройства", err)
	}
	if !mfaEnabled {
		return ErrNotFound
	}
	if err := requireMFAOwnerSessionTx(ctx, tx, staffID, sessionTokenHash); err != nil {
		return err
	}
	if err := expireStaffMFADeviceRotationsTx(ctx, tx, staffID); err != nil {
		return err
	}

	var pendingCiphertext []byte
	err = tx.QueryRow(ctx, `
		SELECT pending_secret_ciphertext
		FROM staff_mfa_device_rotations
		WHERE id = $1 AND staff_id = $2 AND status = 'pending'
		  AND expires_at > now() AND attempts BETWEEN 1 AND 5
		FOR UPDATE
	`, rotationID, staffID).Scan(&pendingCiphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("проверить pending TOTP при завершении замены", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'completed', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE id = $1 AND staff_id = $2 AND status = 'pending'
		  AND expires_at > now() AND attempts BETWEEN 1 AND 5
	`, rotationID, staffID)
	if err != nil {
		return mapDatabaseError("завершить замену MFA-устройства", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	tag, err = tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_secret_ciphertext = $2,
		    mfa_last_counter = $3,
		    mfa_enabled_at = now(),
		    mfa_recovery_codes_rotated_at = now(),
		    updated_at = now()
		WHERE id = $1 AND account_status = 'active' AND mfa_enabled = TRUE
	`, staffID, pendingCiphertext, newCounter)
	if err != nil {
		return mapDatabaseError("активировать новый TOTP-секрет", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_recovery_codes WHERE staff_id = $1", staffID); err != nil {
		return mapDatabaseError("аннулировать старые резервные коды при замене устройства", err)
	}
	if err := insertStaffMFARecoveryHashesTx(ctx, tx, staffID, recoveryHashes); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE staff_sessions
		SET revoked_at = now()
		WHERE staff_id = $1 AND token_hash <> $2 AND revoked_at IS NULL
	`, staffID, sessionTokenHash[:]); err != nil {
		return mapDatabaseError("отозвать остальные сессии после замены MFA-устройства", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.device_rotation.completed', 'staff_account', $1,
			jsonb_build_object(
				'rotation_id', $2::bigint,
				'previous_totp_secret_replaced', TRUE,
				'old_recovery_codes_deleted', TRUE,
				'new_recovery_codes_issued', $3::integer,
				'other_sessions_revoked', TRUE
			))
	`, staffID, rotationID, len(recoveryHashes)); err != nil {
		return mapDatabaseError("записать успешную замену MFA-устройства", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать замену MFA-устройства", err)
	}
	return nil
}

func (r *StaffAuthRepository) CancelStaffMFADeviceRotation(
	ctx context.Context,
	staffID, rotationID int64,
	sessionTokenHash [32]byte,
) error {
	if staffID <= 0 || rotationID <= 0 || sessionTokenHash == ([32]byte{}) {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать отмену замены MFA-устройства", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedStaffID int64
	if err := tx.QueryRow(ctx,
		"SELECT id FROM staff_accounts WHERE id = $1 AND account_status = 'active' FOR UPDATE",
		staffID,
	).Scan(&lockedStaffID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("проверить учётную запись при отмене замены MFA", err)
	}
	if err := requireMFAOwnerSessionTx(ctx, tx, staffID, sessionTokenHash); err != nil {
		return err
	}
	if err := expireStaffMFADeviceRotationsTx(ctx, tx, staffID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'cancelled', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE id = $1 AND staff_id = $2 AND status = 'pending' AND expires_at > now()
	`, rotationID, staffID)
	if err != nil {
		return mapDatabaseError("отменить замену MFA-устройства", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.device_rotation.cancelled', 'staff_account', $1,
			jsonb_build_object('rotation_id', $2::bigint))
	`, staffID, rotationID); err != nil {
		return mapDatabaseError("записать отмену замены MFA-устройства", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать отмену замены MFA-устройства", err)
	}
	return nil
}

func (r *StaffAuthRepository) RotateStaffMFARecoveryCodes(
	ctx context.Context,
	staffID int64,
	currentCounter int64,
	sessionTokenHash [32]byte,
	recoveryHashes [][32]byte,
) error {
	if staffID <= 0 || currentCounter < 0 || sessionTokenHash == ([32]byte{}) ||
		len(recoveryHashes) != staffMFARecoveryHashCount {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать перевыпуск резервных кодов MFA", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var mfaEnabled bool
	if err := tx.QueryRow(ctx, `
		SELECT mfa_enabled FROM staff_accounts
		WHERE id = $1 AND account_status = 'active'
		FOR UPDATE
	`, staffID).Scan(&mfaEnabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("заблокировать учётную запись при перевыпуске recovery-кодов", err)
	}
	if !mfaEnabled {
		return ErrNotFound
	}
	if err := requireMFAOwnerSessionTx(ctx, tx, staffID, sessionTokenHash); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_last_counter = $2,
		    mfa_recovery_codes_rotated_at = now(),
		    updated_at = now()
		WHERE id = $1 AND account_status = 'active'
		  AND mfa_enabled = TRUE AND mfa_last_counter < $2
	`, staffID, currentCounter)
	if err != nil {
		return mapDatabaseError("зафиксировать повторную проверку TOTP перед перевыпуском recovery-кодов", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_recovery_codes WHERE staff_id = $1", staffID); err != nil {
		return mapDatabaseError("аннулировать прежние резервные коды", err)
	}
	if err := insertStaffMFARecoveryHashesTx(ctx, tx, staffID, recoveryHashes); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE staff_sessions
		SET revoked_at = now()
		WHERE staff_id = $1 AND token_hash <> $2 AND revoked_at IS NULL
	`, staffID, sessionTokenHash[:]); err != nil {
		return mapDatabaseError("отозвать остальные сессии после перевыпуска recovery-кодов", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.recovery_codes.rotated', 'staff_account', $1,
			jsonb_build_object('old_codes_deleted', TRUE, 'new_codes_issued', $2::integer,
			                   'other_sessions_revoked', TRUE))
	`, staffID, len(recoveryHashes)); err != nil {
		return mapDatabaseError("записать перевыпуск резервных кодов MFA", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать перевыпуск резервных кодов MFA", err)
	}
	return nil
}

const staffMFARecoveryHashCount = 10

func insertStaffMFARecoveryHashesTx(
	ctx context.Context,
	tx pgx.Tx,
	staffID int64,
	hashes [][32]byte,
) error {
	for _, digest := range hashes {
		if _, err := tx.Exec(ctx, `
			INSERT INTO staff_mfa_recovery_codes (staff_id, code_hash)
			VALUES ($1, $2)
		`, staffID, digest[:]); err != nil {
			return mapDatabaseError("сохранить новые хеши резервных кодов MFA", err)
		}
	}
	return nil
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
		FROM staff_accounts
		WHERE id = $1
		  AND account_status = 'active'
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
		UPDATE staff_accounts
		SET mfa_last_counter = $3, updated_at = now()
		WHERE id = $1
		  AND auth_version = $2
		  AND account_status = 'active'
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
		UPDATE staff_sessions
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
			SELECT 1 FROM staff_sessions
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
		FROM staff_sessions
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

func expireStaffMFADeviceRotationsTx(ctx context.Context, tx pgx.Tx, staffID int64) error {
	rows, err := tx.Query(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'expired', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE staff_id = $1 AND status = 'pending' AND expires_at <= now()
		RETURNING id
	`, staffID)
	if err != nil {
		return mapDatabaseError("закрыть истёкшие процедуры замены MFA-устройства", err)
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return mapDatabaseError("прочитать истёкшую процедуру замены MFA", err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return mapDatabaseError("завершить чтение истёкших процедур замены MFA", err)
	}
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'staff.mfa.device_rotation.expired', 'staff_account', $1,
				jsonb_build_object('rotation_id', $2::bigint))
		`, staffID, id); err != nil {
			return mapDatabaseError("записать истечение срока замены MFA-устройства", err)
		}
	}
	return nil
}

// cancelPendingStaffMFADeviceRotationsTx invalidates staged TOTP secrets whenever
// account credentials or access state change. It must run in the caller's transaction.
func cancelPendingStaffMFADeviceRotationsTx(ctx context.Context, tx pgx.Tx, staffID int64) (int64, error) {
	if staffID <= 0 {
		return 0, ErrInvalidInput
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'cancelled', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE staff_id = $1 AND status = 'pending'
	`, staffID)
	if err != nil {
		return 0, mapDatabaseError("аннулировать ожидающую замену MFA-устройства", err)
	}
	return tag.RowsAffected(), nil
}
