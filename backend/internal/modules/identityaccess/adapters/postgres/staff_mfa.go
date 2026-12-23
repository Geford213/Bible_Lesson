package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StaffAuth) CreateMFAChallenge(ctx context.Context, tokenHash [32]byte, challenge domain.StaffMFAChallenge) error {
	if !r.available() || tokenHash == ([32]byte{}) || !challenge.StaffID.Valid() ||
		challenge.AuthVersion <= 0 ||
		(challenge.Type != domain.MFAChallengeLogin && challenge.Type != domain.MFAChallengeEnroll) ||
		challenge.ExpiresAt.IsZero() || !challenge.ExpiresAt.After(time.Now()) {
		return domain.ErrInvalidInput
	}
	if (challenge.Type == domain.MFAChallengeEnroll && len(challenge.PendingSecretCiphertext) < 48) ||
		(challenge.Type == domain.MFAChallengeLogin && len(challenge.PendingSecretCiphertext) != 0) {
		return domain.ErrInvalidInput
	}
	if _, err := r.pool.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE consumed_at IS NOT NULL OR expires_at <= now()"); err != nil {
		return mapIdentityDBError(err)
	}
	var pendingSecret any
	if len(challenge.PendingSecretCiphertext) > 0 {
		pendingSecret = challenge.PendingSecretCiphertext
	}
	tag, err := r.pool.Exec(ctx, `
		WITH eligible_staff AS (
			UPDATE staff_accounts
			SET mfa_challenge_last_issued_at = now()
			WHERE id = $2
			  AND account_status = 'active'
			  AND auth_version = $6
			  AND (mfa_challenge_last_issued_at IS NULL
			       OR mfa_challenge_last_issued_at < now() - INTERVAL '10 seconds')
			RETURNING id, auth_version
		)
		INSERT INTO staff_mfa_challenges
			(token_hash, staff_id, auth_version, challenge_type, pending_secret_ciphertext, expires_at)
		SELECT $1, eligible_staff.id, eligible_staff.auth_version, $3, $4, $5
		FROM eligible_staff
	`, tokenHash[:], int64(challenge.StaffID), string(challenge.Type), pendingSecret, challenge.ExpiresAt, challenge.AuthVersion)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (r *StaffAuth) GetMFAChallenge(ctx context.Context, tokenHash [32]byte) (domain.StaffMFAChallenge, error) {
	if !r.available() || tokenHash == ([32]byte{}) {
		return domain.StaffMFAChallenge{}, domain.ErrInvalidInput
	}
	var challenge domain.StaffMFAChallenge
	err := r.pool.QueryRow(ctx, `
		UPDATE staff_mfa_challenges challenge
		SET attempts = challenge.attempts + 1
		FROM staff_accounts account
		WHERE challenge.token_hash = $1
		  AND challenge.consumed_at IS NULL
		  AND challenge.expires_at > now()
		  AND challenge.attempts < 5
		  AND account.id = challenge.staff_id
		  AND account.account_status = 'active'
		  AND account.auth_version = challenge.auth_version
		RETURNING challenge.staff_id, challenge.challenge_type,
		          COALESCE(challenge.pending_secret_ciphertext, ''::bytea),
		          challenge.expires_at, challenge.auth_version
	`, tokenHash[:]).Scan(
		&challenge.StaffID, &challenge.Type, &challenge.PendingSecretCiphertext,
		&challenge.ExpiresAt, &challenge.AuthVersion,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffMFAChallenge{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StaffMFAChallenge{}, mapIdentityDBError(err)
	}
	return challenge, nil
}

func (r *StaffAuth) GetMFAChallengeStaffID(ctx context.Context, tokenHash [32]byte) (domain.StaffID, error) {
	if !r.available() || tokenHash == ([32]byte{}) {
		return 0, domain.ErrInvalidInput
	}
	var staffID domain.StaffID
	err := r.pool.QueryRow(ctx, `
		SELECT challenge.staff_id
		FROM staff_mfa_challenges challenge
		JOIN staff_accounts account
		  ON account.id = challenge.staff_id
		 AND account.account_status = 'active'
		 AND account.auth_version = challenge.auth_version
		WHERE challenge.token_hash = $1
		  AND challenge.consumed_at IS NULL
		  AND challenge.expires_at > now()
		  AND challenge.challenge_type IN ('login', 'enroll')
	`, tokenHash[:]).Scan(&staffID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	return staffID, nil
}

func (r *StaffAuth) GetMFASecretCiphertext(ctx context.Context, staffID domain.StaffID) ([]byte, error) {
	if !r.available() || !staffID.Valid() {
		return nil, domain.ErrInvalidInput
	}
	var ciphertext []byte
	err := r.pool.QueryRow(ctx, `
		SELECT mfa_secret_ciphertext
		FROM staff_accounts
		WHERE id = $1 AND account_status = 'active' AND mfa_enabled = TRUE
	`, int64(staffID)).Scan(&ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, mapIdentityDBError(err)
	}
	return ciphertext, nil
}

func (r *StaffAuth) CompleteMFAEnrollment(
	ctx context.Context,
	tokenHash [32]byte,
	staffID domain.StaffID,
	secretCiphertext []byte,
	counter int64,
	recoveryHashes [][32]byte,
	session domain.StaffSession,
) error {
	if !r.available() || tokenHash == ([32]byte{}) || !staffID.Valid() ||
		len(secretCiphertext) < 48 || counter < 0 ||
		len(recoveryHashes) != staffMFARecoveryHashCount || session.StaffID != staffID {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var authVersion int64
	err = tx.QueryRow(ctx, `
		SELECT auth_version FROM staff_accounts
		WHERE id = $1 AND account_status = 'active' AND mfa_enabled = FALSE
		FOR UPDATE
	`, int64(staffID)).Scan(&authVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapIdentityDBError(err)
	}
	if session.AuthVersion != authVersion {
		return domain.ErrNotFound
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_challenges
		SET consumed_at = now()
		WHERE token_hash = $1 AND staff_id = $2 AND challenge_type = 'enroll'
		  AND consumed_at IS NULL AND expires_at > now() AND attempts <= 5
		  AND auth_version = $3
	`, tokenHash[:], int64(staffID), authVersion)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	tag, err = tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_enabled = TRUE, mfa_secret_ciphertext = $2,
		    mfa_last_counter = $3, auth_version = auth_version + 1,
		    mfa_challenge_last_issued_at = NULL, mfa_enabled_at = now(),
		    mfa_recovery_codes_rotated_at = now(), updated_at = now()
		WHERE id = $1 AND account_status = 'active' AND mfa_enabled = FALSE
	`, int64(staffID), secretCiphertext, counter)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	if err := insertStaffMFARecoveryHashesTx(ctx, tx, staffID, recoveryHashes); err != nil {
		return err
	}
	// Enrollment increments auth_version above; bind the first verified session
	// to the post-enrollment credential version in the same transaction.
	enrollmentSession := session
	enrollmentSession.AuthVersion++
	if err := insertStaffSessionTx(ctx, tx, enrollmentSession); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.enable', 'staff_account', $1,
		        jsonb_build_object('recovery_codes_issued', $2::integer))
	`, int64(staffID), len(recoveryHashes)); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func (r *StaffAuth) CompleteMFALogin(
	ctx context.Context,
	tokenHash [32]byte,
	staffID domain.StaffID,
	counter *int64,
	recoveryHash *[32]byte,
	session domain.StaffSession,
) error {
	if !r.available() || tokenHash == ([32]byte{}) || !staffID.Valid() ||
		(counter == nil) == (recoveryHash == nil) || session.StaffID != staffID {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var authVersion int64
	err = tx.QueryRow(ctx, `
		SELECT auth_version FROM staff_accounts
		WHERE id = $1 AND account_status = 'active' AND mfa_enabled = TRUE
		FOR UPDATE
	`, int64(staffID)).Scan(&authVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("complete MFA login: active MFA account missing: %w", domain.ErrNotFound)
	}
	if err != nil {
		return mapIdentityDBError(err)
	}
	if session.AuthVersion != authVersion {
		return fmt.Errorf("complete MFA login: session auth_version mismatch (session=%d account=%d): %w", session.AuthVersion, authVersion, domain.ErrNotFound)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_challenges
		SET consumed_at = now()
		WHERE token_hash = $1 AND staff_id = $2 AND challenge_type = 'login'
		  AND consumed_at IS NULL AND expires_at > now() AND attempts <= 5
		  AND auth_version = $3
	`, tokenHash[:], int64(staffID), authVersion)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("complete MFA login: challenge missing, expired, consumed or stale auth_version: %w", domain.ErrNotFound)
	}
	if recoveryHash != nil {
		tag, err = tx.Exec(ctx, `
			DELETE FROM staff_mfa_recovery_codes WHERE staff_id = $1 AND code_hash = $2
		`, int64(staffID), recoveryHash[:])
		if err != nil {
			return mapIdentityDBError(err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("complete MFA login: recovery code hash not found or already consumed: %w", domain.ErrNotFound)
		}
	} else {
		tag, err = tx.Exec(ctx, `
			UPDATE staff_accounts
			SET mfa_last_counter = $2
			WHERE id = $1 AND account_status = 'active'
			  AND mfa_enabled = TRUE AND mfa_last_counter < $2
		`, int64(staffID), *counter)
		if err != nil {
			return mapIdentityDBError(err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("complete MFA login: TOTP counter already consumed or account changed: %w", domain.ErrNotFound)
		}
	}
	if err := insertStaffSessionTx(ctx, tx, session); err != nil {
		return fmt.Errorf("complete MFA login: insert authenticated session: %w", err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func (r *StaffAuth) RecordStaffMFAReauthentication(
	ctx context.Context,
	staffID domain.StaffID,
	sessionTokenHash [32]byte,
	expectedAuthVersion, currentCounter int64,
) error {
	if !r.available() || !staffID.Valid() || sessionTokenHash == ([32]byte{}) ||
		expectedAuthVersion <= 0 || currentCounter < 0 {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var authVersion int64
	err = tx.QueryRow(ctx, `
		SELECT auth_version
		FROM staff_accounts
		WHERE id = $1 AND account_status = 'active'
		  AND mfa_enabled = TRUE AND mfa_secret_ciphertext IS NOT NULL
		FOR UPDATE
	`, int64(staffID)).Scan(&authVersion)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && authVersion != expectedAuthVersion) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapIdentityDBError(err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_last_counter = $3, updated_at = now()
		WHERE id = $1 AND auth_version = $2 AND account_status = 'active'
		  AND mfa_enabled = TRUE AND mfa_last_counter < $3
	`, int64(staffID), expectedAuthVersion, currentCounter)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	tag, err = tx.Exec(ctx, `
		UPDATE staff_sessions SET mfa_verified_at = now()
		WHERE staff_id = $1 AND token_hash = $2
		  AND revoked_at IS NULL AND expires_at > now()
		  AND mfa_verified_at IS NOT NULL
		  AND last_seen_at > now() - INTERVAL '15 minutes'
	`, int64(staffID), sessionTokenHash[:])
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	var freshlyVerified bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_sessions
			WHERE staff_id = $1 AND token_hash = $2
			  AND revoked_at IS NULL AND mfa_verified_at > now() - INTERVAL '5 minutes'
		)
	`, int64(staffID), sessionTokenHash[:]).Scan(&freshlyVerified); err != nil {
		return mapIdentityDBError(err)
	}
	if !freshlyVerified {
		return domain.ErrNotFound
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func (r *StaffAuth) GetStaffMFAStatus(ctx context.Context, staffID domain.StaffID) (domain.StaffMFAStatus, error) {
	if !r.available() || !staffID.Valid() {
		return domain.StaffMFAStatus{}, domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.StaffMFAStatus{}, mapIdentityDBError(err)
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
		       (SELECT rotation.id FROM staff_mfa_device_rotations rotation
		        WHERE rotation.staff_id = account.id AND rotation.status = 'pending' AND rotation.expires_at > now()
		        ORDER BY rotation.created_at DESC LIMIT 1),
		       (SELECT min(rotation.expires_at) FROM staff_mfa_device_rotations rotation
		        WHERE rotation.staff_id = account.id AND rotation.status = 'pending' AND rotation.expires_at > now())
		FROM staff_accounts account
		WHERE account.id = $1 AND account.account_status = 'active'
	`, int64(staffID)).Scan(
		&status.Enabled, &status.DeviceConnected, &configuredAt,
		&status.RecoveryCodesRemaining, &rotatedAt, &rotationID, &rotationExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffMFAStatus{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StaffMFAStatus{}, mapIdentityDBError(err)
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
		return domain.StaffMFAStatus{}, mapIdentityDBError(err)
	}
	return status, nil
}

func (r *StaffAuth) StartStaffMFADeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	sessionTokenHash [32]byte,
	currentCounter int64,
	pendingCiphertext []byte,
	expiresAt time.Time,
) (int64, error) {
	if !r.available() || !staffID.Valid() || sessionTokenHash == ([32]byte{}) ||
		currentCounter < 0 || len(pendingCiphertext) < 48 ||
		expiresAt.IsZero() || !expiresAt.After(time.Now()) {
		return 0, domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var mfaEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT mfa_enabled FROM staff_accounts
		WHERE id = $1 AND account_status = 'active' FOR UPDATE
	`, int64(staffID)).Scan(&mfaEnabled)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !mfaEnabled) {
		return 0, domain.ErrNotFound
	}
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	if err := requireMFAOwnerSessionTx(ctx, tx, staffID, sessionTokenHash); err != nil {
		return 0, err
	}
	if err := expireStaffMFADeviceRotationsTx(ctx, tx, staffID); err != nil {
		return 0, err
	}
	var pending bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM staff_mfa_device_rotations WHERE staff_id = $1 AND status = 'pending')
	`, int64(staffID)).Scan(&pending); err != nil {
		return 0, mapIdentityDBError(err)
	}
	if pending {
		return 0, domain.ErrConflict
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_accounts SET mfa_last_counter = $2
		WHERE id = $1 AND mfa_enabled = TRUE AND mfa_last_counter < $2
	`, int64(staffID), currentCounter)
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return 0, domain.ErrNotFound
	}
	var rotationID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO staff_mfa_device_rotations (staff_id, pending_secret_ciphertext, expires_at)
		VALUES ($1, $2, $3) RETURNING id
	`, int64(staffID), pendingCiphertext, expiresAt).Scan(&rotationID); err != nil {
		return 0, mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.device_rotation.started', 'staff_account', $1,
		        jsonb_build_object('rotation_id', $2::bigint, 'expires_at', $3::timestamptz))
	`, int64(staffID), rotationID, expiresAt); err != nil {
		return 0, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapIdentityDBError(err)
	}
	return rotationID, nil
}

func (r *StaffAuth) GetStaffMFADeviceRotation(ctx context.Context, staffID domain.StaffID, rotationID int64) (domain.StaffMFADeviceRotation, error) {
	if !r.available() || !staffID.Valid() || rotationID <= 0 {
		return domain.StaffMFADeviceRotation{}, domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffMFADeviceRotation{}, mapIdentityDBError(err)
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
	`, rotationID, int64(staffID)).Scan(
		&rotation.ID, &rotation.StaffID, &rotation.PendingSecretCiphertext,
		&rotation.ExpiresAt, &rotation.Attempts,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffMFADeviceRotation{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StaffMFADeviceRotation{}, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffMFADeviceRotation{}, mapIdentityDBError(err)
	}
	return rotation, nil
}

func (r *StaffAuth) CompleteStaffMFADeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	rotationID int64,
	sessionTokenHash [32]byte,
	newCounter int64,
	recoveryHashes [][32]byte,
) error {
	if !r.available() || !staffID.Valid() || rotationID <= 0 ||
		sessionTokenHash == ([32]byte{}) || newCounter < 0 ||
		len(recoveryHashes) != staffMFARecoveryHashCount {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var mfaEnabled bool
	if err := tx.QueryRow(ctx, `
		SELECT mfa_enabled FROM staff_accounts
		WHERE id = $1 AND account_status = 'active' FOR UPDATE
	`, int64(staffID)).Scan(&mfaEnabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapIdentityDBError(err)
	}
	if !mfaEnabled {
		return domain.ErrNotFound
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
	`, rotationID, int64(staffID)).Scan(&pendingCiphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapIdentityDBError(err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'completed', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE id = $1 AND staff_id = $2 AND status = 'pending'
		  AND expires_at > now() AND attempts BETWEEN 1 AND 5
	`, rotationID, int64(staffID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	tag, err = tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_secret_ciphertext = $2, mfa_last_counter = $3,
		    auth_version = auth_version + 1, mfa_challenge_last_issued_at = NULL,
		    mfa_enabled_at = now(), mfa_recovery_codes_rotated_at = now(), updated_at = now()
		WHERE id = $1 AND account_status = 'active' AND mfa_enabled = TRUE
	`, int64(staffID), pendingCiphertext, newCounter)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_recovery_codes WHERE staff_id = $1", int64(staffID)); err != nil {
		return mapIdentityDBError(err)
	}
	if err := insertStaffMFARecoveryHashesTx(ctx, tx, staffID, recoveryHashes); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE staff_sessions SET revoked_at = now()
		WHERE staff_id = $1 AND token_hash <> $2 AND revoked_at IS NULL
	`, int64(staffID), sessionTokenHash[:]); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.device_rotation.completed', 'staff_account', $1,
		        jsonb_build_object('rotation_id', $2::bigint,
		          'previous_totp_secret_replaced', TRUE, 'old_recovery_codes_deleted', TRUE,
		          'new_recovery_codes_issued', $3::integer, 'other_sessions_revoked', TRUE))
	`, int64(staffID), rotationID, len(recoveryHashes)); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func (r *StaffAuth) CancelStaffMFADeviceRotation(ctx context.Context, staffID domain.StaffID, rotationID int64, sessionTokenHash [32]byte) error {
	if !r.available() || !staffID.Valid() || rotationID <= 0 || sessionTokenHash == ([32]byte{}) {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_accounts WHERE id = $1 AND account_status = 'active' FOR UPDATE", int64(staffID)).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapIdentityDBError(err)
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
	`, rotationID, int64(staffID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.device_rotation.cancelled', 'staff_account', $1,
		        jsonb_build_object('rotation_id', $2::bigint))
	`, int64(staffID), rotationID); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func (r *StaffAuth) RotateStaffMFARecoveryCodes(
	ctx context.Context,
	staffID domain.StaffID,
	currentCounter int64,
	sessionTokenHash [32]byte,
	recoveryHashes [][32]byte,
) error {
	if !r.available() || !staffID.Valid() || currentCounter < 0 ||
		sessionTokenHash == ([32]byte{}) || len(recoveryHashes) != staffMFARecoveryHashCount {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var mfaEnabled bool
	if err := tx.QueryRow(ctx, `
		SELECT mfa_enabled FROM staff_accounts
		WHERE id = $1 AND account_status = 'active' FOR UPDATE
	`, int64(staffID)).Scan(&mfaEnabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapIdentityDBError(err)
	}
	if !mfaEnabled {
		return domain.ErrNotFound
	}
	if err := requireMFAOwnerSessionTx(ctx, tx, staffID, sessionTokenHash); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_last_counter = $2, mfa_recovery_codes_rotated_at = now(), updated_at = now()
		WHERE id = $1 AND account_status = 'active'
		  AND mfa_enabled = TRUE AND mfa_last_counter < $2
	`, int64(staffID), currentCounter)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_recovery_codes WHERE staff_id = $1", int64(staffID)); err != nil {
		return mapIdentityDBError(err)
	}
	if err := insertStaffMFARecoveryHashesTx(ctx, tx, staffID, recoveryHashes); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE staff_sessions SET revoked_at = now()
		WHERE staff_id = $1 AND token_hash <> $2 AND revoked_at IS NULL
	`, int64(staffID), sessionTokenHash[:]); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.recovery_codes.rotated', 'staff_account', $1,
		        jsonb_build_object('old_codes_deleted', TRUE, 'new_codes_issued', $2::integer,
		                           'other_sessions_revoked', TRUE))
	`, int64(staffID), len(recoveryHashes)); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}
