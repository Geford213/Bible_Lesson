package repo

import (
	"context"
	"bytes"
	"crypto/sha256"
	"errors"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5"
)

// ProvisionStaffAccount creates an inactive account with a fully initialized
// password credential. User Service activates it only after committing its role.
func (r *StaffAuthRepository) ProvisionStaffAccount(ctx context.Context, displayName, email, passwordHash string) (int64, error) {
	// displayName is retained in the method signature for the existing User
	// Service API contract, but it is User-owned profile data and is deliberately
	// not validated, copied or persisted by Auth.
	_ = displayName
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || len(email) > 254 || passwordHash == "" {
		return 0, domain.ErrInvalidInput
	}
	var staffID int64
	err := r.pool.QueryRow(ctx, `
		INSERT INTO auth.staff_auth_accounts (
			login_email, password_hash, auth_status, must_change_password,
			auth_version, created_at, updated_at
		)
		VALUES ($1, $2, 'inactive', TRUE, 1, now(), now())
		RETURNING id
	`, email, passwordHash).Scan(&staffID)
	if err != nil {
		return 0, mapDatabaseError("provision inactive staff credentials", err)
	}
	return staffID, nil
}


// ProvisionStaffAccountWithIdempotencyKey reserves and completes the Auth
// identity in one transaction. The stable request key is stored only as a hash;
// replay is allowed only while the original temporary credential hash is intact.
func (r *StaffAuthRepository) ProvisionStaffAccountWithIdempotencyKey(
	ctx context.Context,
	actorID int64,
	displayName, email, roleCode string,
	idempotencyKeyHash, requestFingerprint []byte,
	passwordHash string,
	credentialHash, temporaryPasswordDigest []byte,
) (int64, error) {
	_ = displayName // Display name is User-owned; it is included only in the request fingerprint.
	email = strings.ToLower(strings.TrimSpace(email))
	if r == nil || r.pool == nil || actorID <= 0 ||
		email == "" || len(email) > 254 || passwordHash == "" ||
		(roleCode != "administrator" && roleCode != "curator") ||
		len(idempotencyKeyHash) != 32 || len(requestFingerprint) != 32 || len(credentialHash) != 32 || len(temporaryPasswordDigest) != 32 {
		return 0, domain.ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, mapDatabaseError("begin idempotent staff provisioning", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return 0, err
	}

	// Auth independently checks the acting administrator. User Service is a
	// trusted peer, but its actor ID is never accepted without an Auth-side check.
	var authorizedActorID int64
	actorErr := tx.QueryRow(ctx, `
		SELECT actor.staff_id
		  FROM auth.staff_auth_accounts actor
		  JOIN auth.staff_role_assignments assignment
		    ON assignment.staff_id = actor.staff_id AND assignment.revoked_at IS NULL
		  JOIN auth.staff_roles role ON role.id = assignment.role_id
		 WHERE actor.staff_id = $1 AND actor.auth_status = 'active'
		   AND role.role_code = 'administrator'
		 FOR UPDATE OF actor, assignment
	`, actorID).Scan(&authorizedActorID)
	if errors.Is(actorErr, pgx.ErrNoRows) {
		return 0, domain.ErrForbidden
	}
	if actorErr != nil {
		return 0, mapDatabaseError("authorize staff provisioning actor", actorErr)
	}

	var storedFingerprint, storedCredentialHash, storedTemporaryPasswordDigest []byte
	var storedActorID, staffID int64
	lookupErr := tx.QueryRow(ctx, `
		SELECT request_fingerprint, credential_hash_digest, temporary_password_digest, actor_staff_id, staff_id
		  FROM auth.staff_provisioning_commands
		 WHERE idempotency_key_hash = $1
		 FOR UPDATE
	`, idempotencyKeyHash).Scan(
		&storedFingerprint, &storedCredentialHash, &storedTemporaryPasswordDigest, &storedActorID, &staffID,
	)
	if lookupErr == nil {
		if storedActorID != actorID ||
			!bytes.Equal(storedFingerprint, requestFingerprint) ||
			!bytes.Equal(storedTemporaryPasswordDigest, temporaryPasswordDigest) {
			return 0, domain.ErrConflict
		}
		var currentPasswordHash string
		if err := tx.QueryRow(ctx, `
			SELECT password_hash
			  FROM auth.staff_auth_accounts
			 WHERE staff_id = $1
			 FOR UPDATE
		`, staffID).Scan(&currentPasswordHash); err != nil {
			return 0, mapDatabaseError("verify replayed staff credential", err)
		}
		currentCredentialHash := sha256.Sum256([]byte(currentPasswordHash))
		if !bytes.Equal(storedCredentialHash, currentCredentialHash[:]) {
			return 0, domain.ErrConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, mapDatabaseError("commit replayed staff provisioning", err)
		}
		return staffID, nil
	}
	if !errors.Is(lookupErr, pgx.ErrNoRows) {
		return 0, mapDatabaseError("lookup staff provisioning idempotency key", lookupErr)
	}

	if err := tx.QueryRow(ctx, `
		INSERT INTO auth.staff_auth_accounts (
			login_email, password_hash, auth_status, must_change_password,
			auth_version, authorization_revision, created_at, updated_at
		)
		VALUES ($1, $2, 'inactive', TRUE, 1, 1, now(), now())
		RETURNING staff_id
	`, email, passwordHash).Scan(&staffID); err != nil {
		return 0, mapDatabaseError("create idempotent inactive staff credentials", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.staff_provisioning_commands (
			idempotency_key_hash, request_fingerprint, actor_staff_id,
			staff_id, credential_hash_digest, temporary_password_digest
		) VALUES ($1, $2, $3, $4, $5, $6)
	`, idempotencyKeyHash, requestFingerprint, actorID, staffID, credentialHash, temporaryPasswordDigest); err != nil {
		return 0, mapDatabaseError("persist staff provisioning idempotency record", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapDatabaseError("commit idempotent staff provisioning", err)
	}
	return staffID, nil
}

// ResetStaffPassword remains for legacy callers. New callers must use the
// idempotent variant so a lost response cannot strand the generated credential.
func (r *StaffAuthRepository) ResetStaffPassword(ctx context.Context, actorID, targetID int64, passwordHash string) error {
	return r.resetStaffPassword(ctx, actorID, targetID, passwordHash, nil, nil, nil, nil)
}

// ResetStaffPasswordWithIdempotencyKey commits the credential mutation and its
// replay record atomically. Replays return success only while the exact
// credential produced by the original command remains installed.
func (r *StaffAuthRepository) ResetStaffPasswordWithIdempotencyKey(
	ctx context.Context,
	actorID, targetID int64,
	passwordHash string,
	keyHash, fingerprint, credentialDigest, temporaryPasswordDigest []byte,
) error {
	if len(keyHash) != 32 || len(fingerprint) != 32 || len(credentialDigest) != 32 || len(temporaryPasswordDigest) != 32 {
		return domain.ErrInvalidInput
	}
	return r.resetStaffPassword(ctx, actorID, targetID, passwordHash, keyHash, fingerprint, credentialDigest, temporaryPasswordDigest)
}

func (r *StaffAuthRepository) resetStaffPassword(
	ctx context.Context, actorID, targetID int64, passwordHash string,
	keyHash, fingerprint, credentialDigest, temporaryPasswordDigest []byte,
) error {
	if r == nil || r.pool == nil || actorID <= 0 || targetID <= 0 || actorID == targetID || passwordHash == "" {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("begin staff password reset", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return err
	}

	var adminRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM auth.staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return domain.ErrInvalidState }
		return mapDatabaseError("lock administrator role for password reset", err)
	}
	var actorIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM auth.staff_role_assignments assignment
			JOIN auth.staff_auth_accounts actor ON actor.id = assignment.staff_id
			WHERE assignment.staff_id = $1 AND assignment.role_id = $2
			  AND assignment.revoked_at IS NULL AND actor.auth_status = 'active'
		)
	`, actorID, adminRoleID).Scan(&actorIsAdmin); err != nil {
		return mapDatabaseError("verify administrator for password reset", err)
	}
	if !actorIsAdmin { return domain.ErrForbidden }

	if len(keyHash) != 0 {
		var storedFingerprint, storedCredentialDigest, storedTemporaryPasswordDigest []byte
		var storedActorID, storedTargetID int64
		err := tx.QueryRow(ctx, `
			SELECT request_fingerprint, credential_hash_digest, temporary_password_digest, actor_staff_id, target_staff_id
			  FROM auth.staff_password_reset_commands
			 WHERE idempotency_key_hash = $1
			 FOR UPDATE
		`, keyHash).Scan(&storedFingerprint, &storedCredentialDigest, &storedTemporaryPasswordDigest, &storedActorID, &storedTargetID)
		if err == nil {
			if storedActorID != actorID || storedTargetID != targetID ||
				!bytes.Equal(storedFingerprint, fingerprint) ||
				!bytes.Equal(storedTemporaryPasswordDigest, temporaryPasswordDigest) {
				return domain.ErrConflict
			}
			var currentPasswordHash string
			if err := tx.QueryRow(ctx, "SELECT password_hash FROM auth.staff_auth_accounts WHERE staff_id = $1 FOR UPDATE", targetID).Scan(&currentPasswordHash); err != nil {
				return mapDatabaseError("verify replayed staff password reset", err)
			}
			currentDigest := sha256.Sum256([]byte(currentPasswordHash))
			if !bytes.Equal(storedCredentialDigest, currentDigest[:]) {
				return domain.ErrConflict
			}
			if err := tx.Commit(ctx); err != nil {
				return mapDatabaseError("commit replayed staff password reset", err)
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return mapDatabaseError("lookup staff password reset idempotency key", err)
		}
	}

	var targetStatus string
	if err := tx.QueryRow(ctx, "SELECT auth_status FROM auth.staff_auth_accounts WHERE id = $1 FOR UPDATE", targetID).Scan(&targetStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return domain.ErrNotFound }
		return mapDatabaseError("lock password reset target", err)
	}
	if targetStatus != "active" { return domain.ErrInvalidState }
	if _, err := tx.Exec(ctx, `
		UPDATE auth.staff_auth_accounts
		SET password_hash = $2, must_change_password = TRUE,
		    auth_version = auth_version + 1, mfa_challenge_last_issued_at = NULL, updated_at = now()
		WHERE id = $1
	`, targetID, passwordHash); err != nil {
		return mapDatabaseError("persist temporary staff password", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM auth.staff_mfa_challenges WHERE staff_id = $1", targetID); err != nil {
		return mapDatabaseError("invalidate staff MFA challenges after password reset", err)
	}
	cancelledRotations, err := cancelPendingStaffMFADeviceRotationsTx(ctx, tx, targetID)
	if err != nil { return err }
	sessionTag, err := tx.Exec(ctx, "UPDATE auth.staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", targetID)
	if err != nil { return mapDatabaseError("revoke target sessions after password reset", err) }
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.password.reset', 'staff_account', $2::bigint::text,
		        jsonb_build_object('must_change_password', TRUE, 'sessions_revoked', $3::bigint,
		                           'pending_mfa_rotations_cancelled', $4::bigint))
	`, actorID, targetID, sessionTag.RowsAffected(), cancelledRotations); err != nil {
		return mapDatabaseError("audit staff password reset", err)
	}
	if len(keyHash) != 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth.staff_password_reset_commands
				(idempotency_key_hash, request_fingerprint, actor_staff_id, target_staff_id, credential_hash_digest, temporary_password_digest)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, keyHash, fingerprint, actorID, targetID, credentialDigest, temporaryPasswordDigest); err != nil {
			return mapDatabaseError("persist staff password reset idempotency record", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("commit staff password reset", err)
	}
	return nil
}

// SetStaffAccountStatus updates Auth-owned account state and invalidates every
// credential/session artifact whose validity depends on the old state.
func (r *StaffAuthRepository) SetStaffAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if actorID <= 0 || targetID <= 0 || actorID == targetID || (status != "active" && status != "inactive") {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("begin staff account status change", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return err
	}
	var adminRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM auth.staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrInvalidState
		}
		return mapDatabaseError("lock administrator role for status change", err)
	}
	var actorIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM auth.staff_role_assignments assignment
			JOIN auth.staff_auth_accounts actor ON actor.id = assignment.staff_id
			WHERE assignment.staff_id = $1 AND assignment.role_id = $2
			  AND assignment.revoked_at IS NULL AND actor.auth_status = 'active'
		)
	`, actorID, adminRoleID).Scan(&actorIsAdmin); err != nil {
		return mapDatabaseError("verify administrator for status change", err)
	}
	if !actorIsAdmin {
		return domain.ErrInvalidState
	}

	var oldStatus string
	if err := tx.QueryRow(ctx, "SELECT auth_status FROM auth.staff_auth_accounts WHERE id = $1 FOR UPDATE", targetID).Scan(&oldStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapDatabaseError("lock target staff account for status change", err)
	}
	if oldStatus == status {
		return tx.Commit(ctx)
	}
	if status == "active" {
		var hasActiveRole bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM auth.staff_role_assignments
				 WHERE staff_id = $1 AND revoked_at IS NULL
			)
		`, targetID).Scan(&hasActiveRole); err != nil {
			return mapDatabaseError("verify initial staff authorization before activation", err)
		}
		if !hasActiveRole {
			return domain.ErrInvalidState
		}
	}
	var targetIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM auth.staff_role_assignments
			WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL
		)
	`, targetID, adminRoleID).Scan(&targetIsAdmin); err != nil {
		return mapDatabaseError("check target administrator role", err)
	}
	if targetIsAdmin && oldStatus == "active" && status == "inactive" {
		var activeAdmins int
		if err := tx.QueryRow(ctx, `
			SELECT count(*)
			FROM auth.staff_role_assignments assignment
			JOIN auth.staff_auth_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1 AND assignment.revoked_at IS NULL
			  AND account.auth_status = 'active'
		`, adminRoleID).Scan(&activeAdmins); err != nil {
			return mapDatabaseError("count active administrators", err)
		}
		if activeAdmins <= 1 {
			return domain.ErrInvalidState
		}
	}
	var newAuthorizationRevision int64
	if err := tx.QueryRow(ctx, `
		UPDATE auth.staff_auth_accounts
		   SET auth_status = $2,
		       auth_version = auth_version + 1,
		       authorization_revision = authorization_revision + 1,
		       mfa_challenge_last_issued_at = NULL,
		       updated_at = clock_timestamp()
		 WHERE staff_id = $1
		 RETURNING authorization_revision
	`, targetID, status).Scan(&newAuthorizationRevision); err != nil {
		return mapDatabaseError("update staff account status", err)
	}
	var cancelledRotations int64
	if status != "active" {
		if _, err := tx.Exec(ctx, "DELETE FROM auth.staff_mfa_challenges WHERE staff_id = $1", targetID); err != nil {
			return mapDatabaseError("invalidate staff MFA challenges after deactivation", err)
		}
		cancelledRotations, err = cancelPendingStaffMFADeviceRotationsTx(ctx, tx, targetID)
		if err != nil {
			return err
		}
	}
	sessionTag, err := tx.Exec(ctx, "UPDATE auth.staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", targetID)
	if err != nil {
		return mapDatabaseError("revoke sessions after staff status change", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.account.status_change', 'staff_account', $2::bigint::text,
		        jsonb_build_object('from', $3::text, 'to', $4::text,
		                           'sessions_revoked', $5::bigint,
		                           'pending_mfa_rotations_cancelled', $6::bigint))
	`, actorID, targetID, oldStatus, status, sessionTag.RowsAffected(), cancelledRotations); err != nil {
		return mapDatabaseError("audit staff account status change", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.authorization.changed', 'staff_account', $2::bigint::text,
		        jsonb_build_object(
		            'account_status', $3::text,
		            'authorization_revision', $4::bigint
		        ))
	`, actorID, targetID, status, newAuthorizationRevision); err != nil {
		return mapDatabaseError("publish staff authorization status change", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("commit staff account status change", err)
	}
	return nil
}

// ResetStaffMFAByAdmin completes only after Auth Service has freshly reauthenticated
// the actor and recorded the current MFA proof against the live session.
func (r *StaffAuthRepository) ResetStaffMFAByAdmin(
	ctx context.Context,
	actorID, targetID int64,
	actorSessionHash [32]byte,
	expectedActorAuthVersion int64,
	confirmationEmail, reason string,
) error {
	confirmationEmail = strings.ToLower(strings.TrimSpace(confirmationEmail))
	reason = strings.TrimSpace(reason)
	if actorID <= 0 || targetID <= 0 || actorID == targetID ||
		actorSessionHash == ([32]byte{}) || expectedActorAuthVersion <= 0 ||
		confirmationEmail == "" || len(confirmationEmail) > 254 ||
		len(reason) < 10 || len(reason) > 500 || strings.ContainsAny(reason, "\r\n\t") {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("begin administrative MFA reset", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return err
	}
	var adminRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM auth.staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrInvalidState
		}
		return mapDatabaseError("lock administrator role for MFA reset", err)
	}
	var actorOK int64
	err = tx.QueryRow(ctx, `
		SELECT actor.id
		FROM auth.staff_auth_accounts actor
		JOIN auth.staff_role_assignments assignment
		  ON assignment.staff_id = actor.id AND assignment.role_id = $2 AND assignment.revoked_at IS NULL
		JOIN auth.staff_sessions session
		  ON session.staff_id = actor.id AND session.token_hash = $3
		 AND session.revoked_at IS NULL AND session.expires_at > now()
		 AND session.mfa_verified_at > now() - INTERVAL '5 minutes'
		 AND session.last_seen_at > now() - INTERVAL '15 minutes'
		WHERE actor.id = $1 AND actor.auth_status = 'active'
		  AND actor.auth_version = $4 AND actor.mfa_enabled = TRUE
		  AND actor.mfa_secret_ciphertext IS NOT NULL
		FOR SHARE OF actor, assignment, session
	`, actorID, adminRoleID, actorSessionHash[:], expectedActorAuthVersion).Scan(&actorOK)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrInvalidState
	}
	if err != nil {
		return mapDatabaseError("verify current administrator MFA session", err)
	}
	var recentlyReset bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM auth.security_events
			WHERE actor_staff_id = $1 AND action = 'staff.mfa.reset'
			  AND occurred_at > now() - INTERVAL '60 seconds'
		)
	`, actorID).Scan(&recentlyReset); err != nil {
		return mapDatabaseError("check administrative MFA reset cooldown", err)
	}
	if recentlyReset {
		return domain.ErrRateLimited
	}

	var targetEmail, targetStatus string
	var targetMFAEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT login_email, auth_status, mfa_enabled FROM auth.staff_auth_accounts WHERE id = $1 FOR UPDATE
	`, targetID).Scan(&targetEmail, &targetStatus, &targetMFAEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("lock target staff account for MFA reset", err)
	}
	if targetStatus != "active" || !targetMFAEnabled {
		return domain.ErrInvalidState
	}
	if targetEmail == "" || !strings.EqualFold(targetEmail, confirmationEmail) {
		return domain.ErrInvalidInput
	}

	var targetIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM auth.staff_role_assignments WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL)
	`, targetID, adminRoleID).Scan(&targetIsAdmin); err != nil {
		return mapDatabaseError("check target administrator role for MFA reset", err)
	}
	if targetIsAdmin {
		var enabledAdmins int
		if err := tx.QueryRow(ctx, `
			SELECT count(*)
			FROM auth.staff_role_assignments assignment
			JOIN auth.staff_auth_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1 AND assignment.revoked_at IS NULL
			  AND account.auth_status = 'active' AND account.mfa_enabled = TRUE
			  AND account.mfa_secret_ciphertext IS NOT NULL
		`, adminRoleID).Scan(&enabledAdmins); err != nil {
			return mapDatabaseError("count MFA-enabled administrators", err)
		}
		if enabledAdmins <= 1 {
			return domain.ErrInvalidState
		}
	}
	rotationTag, err := tx.Exec(ctx, `
		UPDATE auth.staff_mfa_device_rotations
		SET status = 'cancelled', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE staff_id = $1 AND status = 'pending'
	`, targetID)
	if err != nil {
		return mapDatabaseError("cancel pending target MFA rotations", err)
	}
	recoveryTag, err := tx.Exec(ctx, "DELETE FROM auth.staff_mfa_recovery_codes WHERE staff_id = $1", targetID)
	if err != nil {
		return mapDatabaseError("delete target MFA recovery codes", err)
	}
	challengeTag, err := tx.Exec(ctx, "DELETE FROM auth.staff_mfa_challenges WHERE staff_id = $1", targetID)
	if err != nil {
		return mapDatabaseError("delete target MFA challenges", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE auth.staff_auth_accounts
		SET mfa_enabled = FALSE, mfa_secret_ciphertext = NULL, mfa_enabled_at = NULL,
		    mfa_recovery_codes_rotated_at = NULL, mfa_last_counter = -1,
		    auth_version = auth_version + 1, mfa_challenge_last_issued_at = NULL,
		    updated_at = now()
		WHERE id = $1 AND auth_status = 'active' AND mfa_enabled = TRUE
	`, targetID)
	if err != nil {
		return mapDatabaseError("reset target MFA secret", err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrInvalidState
	}
	sessionTag, err := tx.Exec(ctx, "UPDATE auth.staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", targetID)
	if err != nil {
		return mapDatabaseError("revoke target sessions after MFA reset", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.reset', 'staff_account', $2::bigint::text,
		        jsonb_build_object('reason', $3::text, 'totp_secret_deleted', TRUE,
		          'totp_counter_reset', TRUE, 'sessions_revoked', $4::bigint,
		          'recovery_codes_deleted', $5::bigint, 'challenges_invalidated', $6::bigint,
		          'pending_rotations_invalidated', $7::bigint))
	`, actorID, targetID, reason, sessionTag.RowsAffected(), recoveryTag.RowsAffected(), challengeTag.RowsAffected(), rotationTag.RowsAffected()); err != nil {
		return mapDatabaseError("audit administrative MFA reset", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("commit administrative MFA reset", err)
	}
	return nil
}

// BootstrapAdministrator creates the deployment's first administrator only
// when no administrator-role assignment has ever existed. Unrelated staff
// accounts may already exist; an existing account is never promoted and an
// existing password hash is never replaced by this operation.
func (r *StaffAuthRepository) BootstrapAdministrator(
	ctx context.Context,
	email string,
	passwordHash string,
) (domain.StaffAuthorizationSnapshot, bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if r == nil || r.pool == nil || email == "" || len(email) > 254 || passwordHash == "" {
		return domain.StaffAuthorizationSnapshot{}, false, domain.ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("begin initial administrator bootstrap", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize bootstrap attempts across replicas and with role mutations.
	// This lock is also used by every normal Auth role grant/revoke command.
	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, err
	}

	var administratorRoleID int64
	if err := tx.QueryRow(ctx,
		"SELECT id FROM auth.staff_roles WHERE role_code = 'administrator'",
	).Scan(&administratorRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.StaffAuthorizationSnapshot{}, false, domain.ErrInvalidState
		}
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("find administrator role for bootstrap", err)
	}

	// Automatic bootstrap closes permanently once an administrator assignment
	// has existed, even after its account is disabled or its role is revoked.
	// A count of all staff accounts is insufficient: non-admin staff may exist
	// before the first administrator has been configured.
	var administratorWasAssigned bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			  FROM auth.staff_role_assignments assignment
			 WHERE assignment.role_id = $1
		)
	`, administratorRoleID).Scan(&administratorWasAssigned); err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("check historical administrator assignment before bootstrap", err)
	}

	if administratorWasAssigned {
		// If this deployment is still configured with the original admin email,
		// return its current Auth-owned state without changing the account.
		snapshot, lookupErr := readBootstrapAdministratorSnapshot(ctx, tx, email)
		if errors.Is(lookupErr, pgx.ErrNoRows) {
			if err := tx.Commit(ctx); err != nil {
				return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("finish skipped administrator bootstrap", err)
			}
			return domain.StaffAuthorizationSnapshot{}, false, nil
		}
		if lookupErr != nil {
			return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("read existing bootstrap administrator", lookupErr)
		}
		if snapshot.AccountStatus != "active" || !containsBootstrapRole(snapshot.Roles, "administrator") {
			if err := tx.Commit(ctx); err != nil {
				return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("finish skipped administrator bootstrap", err)
			}
			return domain.StaffAuthorizationSnapshot{}, false, nil
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("finish existing administrator bootstrap", err)
		}
		return snapshot, false, nil
	}

	// Never turn an existing curator, inactive staff account, or legacy account
	// into the bootstrap administrator merely because its email matches config.
	// Operators must choose an unused bootstrap email or recover that account
	// through an explicit audited administration path.
	var existingStaffID int64
	emailErr := tx.QueryRow(ctx,
		"SELECT staff_id FROM auth.staff_auth_accounts WHERE lower(login_email) = lower($1)",
		email,
	).Scan(&existingStaffID)
	if emailErr == nil {
		return domain.StaffAuthorizationSnapshot{}, false, domain.ErrConflict
	}
	if !errors.Is(emailErr, pgx.ErrNoRows) {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("check bootstrap administrator email", emailErr)
	}

	var staffID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO auth.staff_auth_accounts (
			login_email, password_hash, auth_status, must_change_password,
			auth_version, authorization_revision, updated_at
		)
		VALUES ($1, $2, 'active', FALSE, 1, 1, clock_timestamp())
		RETURNING staff_id
	`, email, passwordHash).Scan(&staffID); err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("create initial administrator credentials", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.staff_role_assignments (
			staff_id, role_id, granted_by_staff_id
		)
		VALUES ($1, $2, NULL)
	`, staffID, administratorRoleID); err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("assign initial administrator role", err)
	}

	if err := tx.QueryRow(ctx, `
		UPDATE auth.staff_auth_accounts
		   SET authorization_revision = authorization_revision + 1,
		       updated_at = clock_timestamp()
		 WHERE staff_id = $1
		RETURNING authorization_revision
	`, staffID).Scan(new(int64)); err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("set initial administrator authorization revision", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (
			actor_staff_id, action, entity_type, entity_id, details
		)
		VALUES (
			NULL, 'staff.bootstrap.administrator.created', 'staff_account', $1::bigint::text,
			jsonb_build_object('bootstrap', TRUE)
		)
	`, staffID); err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("audit initial administrator bootstrap", err)
	}

	snapshot, err := readBootstrapAdministratorSnapshot(ctx, tx, email)
	if err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("read newly created bootstrap administrator", err)
	}
	if snapshot.StaffID != staffID || snapshot.AccountStatus != "active" ||
		!containsBootstrapRole(snapshot.Roles, "administrator") {
		return domain.StaffAuthorizationSnapshot{}, false, domain.ErrInvalidState
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.StaffAuthorizationSnapshot{}, false, mapDatabaseError("commit initial administrator bootstrap", err)
	}
	return snapshot, true, nil
}

func readBootstrapAdministratorSnapshot(
	ctx context.Context,
	tx pgx.Tx,
	email string,
) (domain.StaffAuthorizationSnapshot, error) {
	var snapshot domain.StaffAuthorizationSnapshot
	err := tx.QueryRow(ctx, `
		SELECT account.staff_id,
		       account.auth_status,
		       account.authorization_revision,
		       account.login_email,
		       ARRAY(
		           SELECT DISTINCT role.role_code
		             FROM auth.staff_role_assignments assignment
		             JOIN auth.staff_roles role ON role.id = assignment.role_id
		            WHERE assignment.staff_id = account.staff_id
		              AND assignment.revoked_at IS NULL
		            ORDER BY role.role_code
		       ),
		       ARRAY(
		           SELECT DISTINCT permission.permission_code
		             FROM auth.staff_role_assignments assignment
		             JOIN auth.staff_role_permissions role_permission
		               ON role_permission.role_id = assignment.role_id
		             JOIN auth.staff_permissions permission
		               ON permission.id = role_permission.permission_id
		            WHERE assignment.staff_id = account.staff_id
		              AND assignment.revoked_at IS NULL
		            ORDER BY permission.permission_code
		       )
		  FROM auth.staff_auth_accounts account
		 WHERE account.login_email = $1
	`, email).Scan(
		&snapshot.StaffID,
		&snapshot.AccountStatus,
		&snapshot.AuthorizationRevision,
		&snapshot.LoginEmail,
		&snapshot.Roles,
		&snapshot.Permissions,
	)
	if err != nil {
		return domain.StaffAuthorizationSnapshot{}, err
	}
	return snapshot, nil
}

func containsBootstrapRole(roles []string, want string) bool {
	for _, role := range roles {
		if role == want {
			return true
		}
	}
	return false
}
