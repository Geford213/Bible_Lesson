package repo

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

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
		SELECT mfa_enabled FROM auth.staff_auth_accounts
		WHERE id = $1 AND auth_status = 'active'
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
		UPDATE auth.staff_auth_accounts
		SET mfa_last_counter = $2,
		    mfa_recovery_codes_rotated_at = now(),
		    updated_at = now()
		WHERE id = $1 AND auth_status = 'active'
		  AND mfa_enabled = TRUE AND mfa_last_counter < $2
	`, staffID, currentCounter)
	if err != nil {
		return mapDatabaseError("зафиксировать повторную проверку TOTP перед перевыпуском recovery-кодов", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, "DELETE FROM auth.staff_mfa_recovery_codes WHERE staff_id = $1", staffID); err != nil {
		return mapDatabaseError("аннулировать прежние резервные коды", err)
	}
	if err := insertStaffMFARecoveryHashesTx(ctx, tx, staffID, recoveryHashes); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE auth.staff_sessions
		SET revoked_at = now()
		WHERE staff_id = $1 AND token_hash <> $2 AND revoked_at IS NULL
	`, staffID, sessionTokenHash[:]); err != nil {
		return mapDatabaseError("отозвать остальные сессии после перевыпуска recovery-кодов", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.recovery_codes.rotated', 'staff_account', $1::bigint::text,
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
			INSERT INTO auth.staff_mfa_recovery_codes (staff_id, code_hash)
			VALUES ($1, $2)
		`, staffID, digest[:]); err != nil {
			return mapDatabaseError("сохранить новые хеши резервных кодов MFA", err)
		}
	}
	return nil
}
