package repo

import (
	"context"
	"errors"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5"
)

// CreateMFAChallenge stores only a digest of the short-lived challenge token.
func (r *StaffAuthRepository) CreateMFAChallenge(
	ctx context.Context,
	tokenHash [32]byte,
	challenge domain.StaffMFAChallenge,
) error {
	if challenge.StaffID <= 0 || challenge.AuthVersion <= 0 ||
		(challenge.Type != "login" && challenge.Type != "enroll") ||
		challenge.ExpiresAt.IsZero() || !challenge.ExpiresAt.After(time.Now()) {
		return ErrInvalidInput
	}
	if (challenge.Type == "enroll" && len(challenge.PendingSecretCiphertext) < 48) ||
		(challenge.Type == "login" && len(challenge.PendingSecretCiphertext) != 0) {
		return ErrInvalidInput
	}
	if _, err := r.pool.Exec(ctx, `
		DELETE FROM auth.staff_mfa_challenges
		WHERE consumed_at IS NOT NULL OR expires_at <= now()
	`); err != nil {
		return mapDatabaseError("очистить старые MFA challenges", err)
	}
	var pendingSecret any
	if len(challenge.PendingSecretCiphertext) > 0 {
		pendingSecret = challenge.PendingSecretCiphertext
	}
	result, err := r.pool.Exec(ctx, `
		WITH eligible_staff AS (
			UPDATE auth.staff_auth_accounts
			SET mfa_challenge_last_issued_at = now()
			WHERE id = $2
				AND auth_status = 'active'
				AND auth_version = $6
				AND (
					mfa_challenge_last_issued_at IS NULL
					OR mfa_challenge_last_issued_at < now() - INTERVAL '10 seconds'
				)
			RETURNING id, auth_version
		)
		INSERT INTO auth.staff_mfa_challenges
			(token_hash, staff_id, auth_version, challenge_type, pending_secret_ciphertext, expires_at)
		SELECT $1, eligible_staff.id, eligible_staff.auth_version, $3, $4, $5
		FROM eligible_staff
	`, tokenHash[:], challenge.StaffID, challenge.Type, pendingSecret, challenge.ExpiresAt, challenge.AuthVersion)
	if err != nil {
		return mapDatabaseError("создать MFA challenge сотрудника", err)
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

// GetMFAChallenge returns only an unconsumed and unexpired challenge that has attempts left.
func (r *StaffAuthRepository) GetMFAChallenge(ctx context.Context, tokenHash [32]byte) (domain.StaffMFAChallenge, error) {
	var challenge domain.StaffMFAChallenge
	err := r.pool.QueryRow(ctx, `
		UPDATE auth.staff_mfa_challenges AS challenge
		SET attempts = challenge.attempts + 1
		FROM auth.staff_auth_accounts AS account
		WHERE challenge.token_hash = $1
			AND challenge.consumed_at IS NULL
			AND challenge.expires_at > now()
			AND challenge.attempts < 5
			AND account.id = challenge.staff_id
			AND account.auth_status = 'active'
			AND account.auth_version = challenge.auth_version
		RETURNING challenge.staff_id, challenge.challenge_type,
			COALESCE(challenge.pending_secret_ciphertext, ''::bytea),
			challenge.expires_at, challenge.auth_version
	`, tokenHash[:]).Scan(
		&challenge.StaffID, &challenge.Type, &challenge.PendingSecretCiphertext,
		&challenge.ExpiresAt, &challenge.AuthVersion,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffMFAChallenge{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffMFAChallenge{}, mapDatabaseError("получить MFA challenge сотрудника", err)
	}
	return challenge, nil
}

// GetMFAChallengeStaffID is a read-only lookup used by the login limiter.
// Unlike GetMFAChallenge, it must not consume one of the challenge's verification attempts.
func (r *StaffAuthRepository) GetMFAChallengeStaffID(ctx context.Context, tokenHash [32]byte) (int64, error) {
	var staffID int64
	err := r.pool.QueryRow(ctx, `
		SELECT challenge.staff_id
		FROM auth.staff_mfa_challenges AS challenge
		JOIN auth.staff_auth_accounts AS account
		  ON account.id = challenge.staff_id
		 AND account.auth_status = 'active'
		 AND account.auth_version = challenge.auth_version
		WHERE challenge.token_hash = $1
			AND challenge.consumed_at IS NULL
			AND challenge.expires_at > now()
			AND challenge.challenge_type IN ('login', 'enroll')
	`, tokenHash[:]).Scan(&staffID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, mapDatabaseError("определить владельца MFA challenge", err)
	}
	return staffID, nil
}

func (r *StaffAuthRepository) GetMFASecretCiphertext(ctx context.Context, staffID int64) ([]byte, error) {
	if staffID <= 0 {
		return nil, ErrInvalidInput
	}
	var ciphertext []byte
	err := r.pool.QueryRow(ctx, `
		SELECT mfa_secret_ciphertext
		FROM auth.staff_auth_accounts
		WHERE id = $1 AND auth_status = 'active' AND mfa_enabled = TRUE
	`, staffID).Scan(&ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, mapDatabaseError("получить секрет MFA сотрудника", err)
	}
	return ciphertext, nil
}

func (r *StaffAuthRepository) CompleteMFAEnrollment(
	ctx context.Context,
	tokenHash [32]byte,
	staffID int64,
	secretCiphertext []byte,
	counter int64,
	recoveryHashes [][32]byte,
	session domain.StaffSession,
) error {
	if staffID <= 0 || len(secretCiphertext) < 48 || counter < 0 ||
		len(recoveryHashes) == 0 || len(recoveryHashes) > 20 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать включение MFA сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize enrollment with password changes, administrative resets and
	// account deactivation so a pending enrollment cannot commit after them.
	var lockedStaffID, authVersion int64
	if err := tx.QueryRow(ctx, `
		SELECT id, auth_version FROM auth.staff_auth_accounts
		WHERE id = $1 AND auth_status = 'active' AND mfa_enabled = FALSE
		FOR UPDATE
	`, staffID).Scan(&lockedStaffID, &authVersion); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("заблокировать учётную запись для включения MFA", err)
	}

	tag, err := tx.Exec(ctx, `
		UPDATE auth.staff_mfa_challenges
		SET consumed_at = now()
		WHERE token_hash = $1 AND staff_id = $2 AND challenge_type = 'enroll'
			AND consumed_at IS NULL AND expires_at > now() AND attempts <= 5 AND auth_version = $3
	`, tokenHash[:], staffID, authVersion)
	if err != nil {
		return mapDatabaseError("подтвердить MFA challenge", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}

	tag, err = tx.Exec(ctx, `
		UPDATE auth.staff_auth_accounts
		SET mfa_enabled = TRUE, mfa_secret_ciphertext = $2,
			mfa_last_counter = $3, mfa_enabled_at = now(),
			mfa_recovery_codes_rotated_at = now(), updated_at = now()
		WHERE id = $1 AND auth_status = 'active' AND mfa_enabled = FALSE
	`, staffID, secretCiphertext, counter)
	if err != nil {
		return mapDatabaseError("включить MFA сотрудника", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}

	for _, digest := range recoveryHashes {
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth.staff_mfa_recovery_codes (staff_id, code_hash) VALUES ($1, $2)
		`, staffID, digest[:]); err != nil {
			return mapDatabaseError("сохранить резервный код MFA", err)
		}
	}
	if err := insertStaffSession(ctx, tx, session); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.enable', 'staff_account', $1::bigint::text,
			jsonb_build_object('recovery_codes_issued', $2::integer))
	`, staffID, len(recoveryHashes)); err != nil {
		return mapDatabaseError("записать включение MFA", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать включение MFA сотрудника", err)
	}
	return nil
}

// CompleteMFALogin consumes the challenge, optional recovery code and creates
// the session in one transaction. TOTP counters must increase monotonically.
func (r *StaffAuthRepository) CompleteMFALogin(
	ctx context.Context,
	tokenHash [32]byte,
	staffID int64,
	counter *int64,
	recoveryHash *[32]byte,
	session domain.StaffSession,
) error {
	if staffID <= 0 || (counter == nil) == (recoveryHash == nil) {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать MFA-вход сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize MFA completion with password changes, account deactivation and
	// administrative resets. A recovery-code login must not race past a
	// credential change and leave a newly-created session active.
	var lockedStaffID, authVersion int64
	if err := tx.QueryRow(ctx, `
		SELECT id, auth_version FROM auth.staff_auth_accounts
		WHERE id = $1 AND auth_status = 'active' AND mfa_enabled = TRUE
		FOR UPDATE
	`, staffID).Scan(&lockedStaffID, &authVersion); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("заблокировать учётную запись для MFA-входа", err)
	}

	tag, err := tx.Exec(ctx, `
		UPDATE auth.staff_mfa_challenges
		SET consumed_at = now()
		WHERE token_hash = $1 AND staff_id = $2 AND challenge_type = 'login'
			AND consumed_at IS NULL AND expires_at > now() AND attempts <= 5 AND auth_version = $3
	`, tokenHash[:], staffID, authVersion)
	if err != nil {
		return mapDatabaseError("подтвердить MFA challenge входа", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}

	if recoveryHash != nil {
		tag, err = tx.Exec(ctx, `
			DELETE FROM auth.staff_mfa_recovery_codes
			WHERE staff_id = $1 AND code_hash = $2
		`, staffID, recoveryHash[:])
		if err != nil {
			return mapDatabaseError("использовать резервный код MFA", err)
		}
		if tag.RowsAffected() != 1 {
			return ErrNotFound
		}
	} else {
		tag, err = tx.Exec(ctx, `
			UPDATE auth.staff_auth_accounts
			SET mfa_last_counter = $2
			WHERE id = $1 AND auth_status = 'active'
				AND mfa_enabled = TRUE AND mfa_last_counter < $2
		`, staffID, *counter)
		if err != nil {
			return mapDatabaseError("зафиксировать TOTP-счётчик", err)
		}
		if tag.RowsAffected() != 1 {
			return ErrNotFound
		}
	}

	if err := insertStaffSession(ctx, tx, session); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать MFA-вход сотрудника", err)
	}
	return nil
}

func insertStaffSession(ctx context.Context, tx pgx.Tx, session domain.StaffSession) error {
	if session.StaffID <= 0 || session.ExpiresAt.IsZero() || !session.ExpiresAt.After(time.Now()) {
		return ErrInvalidInput
	}
	tag, err := tx.Exec(ctx, `
		WITH session_time AS MATERIALIZED (
			SELECT clock_timestamp() AS occurred_at
		)
		INSERT INTO auth.staff_sessions
			(staff_id, token_hash, csrf_token_hash, expires_at,
			 created_at, last_seen_at, mfa_verified_at, user_agent, ip_address)
		SELECT account.id, $2, $3, $4,
			session_time.occurred_at, session_time.occurred_at, session_time.occurred_at,
			$5, NULLIF($6, '')::inet
		FROM auth.staff_auth_accounts AS account
		CROSS JOIN session_time
		WHERE account.id = $1 AND account.auth_status = 'active'
	`, session.StaffID, session.TokenHash[:], session.CSRFTokenHash[:], session.ExpiresAt,
		session.UserAgent, session.IPAddress)
	if err != nil {
		return mapDatabaseError("создать сессию сотрудника после MFA", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return nil
}
