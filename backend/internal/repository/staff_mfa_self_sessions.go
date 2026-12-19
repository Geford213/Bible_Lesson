package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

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
