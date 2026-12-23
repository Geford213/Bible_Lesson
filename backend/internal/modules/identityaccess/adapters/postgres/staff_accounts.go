package postgres

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffAccounts owns staff-account administration and credential reads directly
// inside Identity & Access. Every privileged mutation rechecks permissions
// transactionally and appends its audit event in the same transaction.
type StaffAccounts struct {
	pool *pgxpool.Pool
}

func NewStaffAccounts(pool *pgxpool.Pool) *StaffAccounts {
	return &StaffAccounts{pool: pool}
}

var _ ports.StaffAccountRepository = (*StaffAccounts)(nil)

func (r *StaffAccounts) available() bool {
	return r != nil && r.pool != nil
}

func (r *StaffAccounts) ListStaffAccounts(ctx context.Context, actorID domain.StaffID) ([]domain.StaffAccount, error) {
	if !r.available() || !actorID.Valid() {
		return nil, domain.ErrInvalidInput
	}
	var isAdministrator bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM staff_accounts actor
			JOIN staff_role_assignments assignment
			  ON assignment.staff_id = actor.id AND assignment.revoked_at IS NULL
			JOIN staff_roles role
			  ON role.id = assignment.role_id AND role.role_code = 'administrator'
			WHERE actor.id = $1 AND actor.account_status = 'active'
		)
	`, int64(actorID)).Scan(&isAdministrator); err != nil {
		return nil, mapIdentityDBError(err)
	}
	if !isAdministrator {
		return nil, domain.ErrInvalidState
	}
	rows, err := r.pool.Query(ctx, `
		SELECT account.id, account.display_name, account.email, account.account_status,
		       account.must_change_password, account.created_at, account.mfa_enabled,
		       account.mfa_last_reset_at,
		       CASE
		           WHEN account.mfa_last_reset_at IS NULL THEN NULL
		           WHEN resetter.id IS NULL THEN 'Оператор (вручную)'
		           ELSE resetter.display_name
		       END,
		       ARRAY(
		           SELECT role.role_code
		           FROM staff_role_assignments assignment
		           JOIN staff_roles role ON role.id = assignment.role_id
		           WHERE assignment.staff_id = account.id AND assignment.revoked_at IS NULL
		           ORDER BY role.role_code
		       )
		FROM staff_accounts account
		LEFT JOIN staff_accounts resetter ON resetter.id = account.mfa_last_reset_by_staff_id
		WHERE account.email IS NOT NULL
		  AND EXISTS (
		      SELECT 1
		      FROM staff_accounts actor
		      JOIN staff_role_assignments assignment
		        ON assignment.staff_id = actor.id AND assignment.revoked_at IS NULL
		      JOIN staff_roles role
		        ON role.id = assignment.role_id AND role.role_code = 'administrator'
		      WHERE actor.id = $1 AND actor.account_status = 'active'
		  )
		ORDER BY account.created_at DESC, account.id DESC
	`, int64(actorID))
	if err != nil {
		return nil, mapIdentityDBError(err)
	}
	defer rows.Close()
	result := make([]domain.StaffAccount, 0)
	for rows.Next() {
		var account domain.StaffAccount
		var resetAt pgtype.Timestamptz
		var resetBy pgtype.Text
		var roleCodes []string
		if err := rows.Scan(
			&account.ID, &account.DisplayName, &account.Email, &account.Status,
			&account.MustChangePassword, &account.CreatedAt, &account.MFAEnabled,
			&resetAt, &resetBy, &roleCodes,
		); err != nil {
			return nil, mapIdentityDBError(err)
		}
		if resetAt.Valid {
			value := resetAt.Time
			account.MFALastResetAt = &value
		}
		if resetBy.Valid {
			value := resetBy.String
			account.MFALastResetByDisplayName = &value
		}
		account.Roles = make([]domain.StaffRole, 0, len(roleCodes))
		for _, role := range roleCodes {
			account.Roles = append(account.Roles, domain.StaffRole(role))
		}
		result = append(result, account)
	}
	if err := rows.Err(); err != nil {
		return nil, mapIdentityDBError(err)
	}
	return result, nil
}

func (r *StaffAccounts) CreateStaffAccount(
	ctx context.Context,
	actorID domain.StaffID,
	params domain.NewStaffAccount,
) (domain.StaffAccount, error) {
	if !r.available() || !actorID.Valid() {
		return domain.StaffAccount{}, domain.ErrInvalidInput
	}
	displayName := strings.TrimSpace(params.DisplayName)
	email := strings.ToLower(strings.TrimSpace(params.Email))
	roleCode := string(params.InitialRole)
	if displayName == "" || len(displayName) > 200 ||
		email == "" || len(email) > 254 || params.PasswordHash == "" ||
		(roleCode != "administrator" && roleCode != "curator") {
		return domain.StaffAccount{}, domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffAccount{}, mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	adminRoleID, err := lockAdministratorRoleTx(ctx, tx)
	if err != nil {
		return domain.StaffAccount{}, err
	}
	if err := requireActiveAdministratorTx(ctx, tx, actorID, adminRoleID); err != nil {
		return domain.StaffAccount{}, err
	}
	var roleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = $1", roleCode).Scan(&roleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.StaffAccount{}, domain.ErrInvalidInput
		}
		return domain.StaffAccount{}, mapIdentityDBError(err)
	}
	var account domain.StaffAccount
	err = tx.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, password_hash, account_status, must_change_password)
		VALUES ($1, $2, $3, 'active', TRUE)
		RETURNING id, display_name, email, account_status, must_change_password, created_at
	`, displayName, email, params.PasswordHash).Scan(
		&account.ID, &account.DisplayName, &account.Email, &account.Status,
		&account.MustChangePassword, &account.CreatedAt,
	)
	if err != nil {
		return domain.StaffAccount{}, mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id)
		VALUES ($1, $2, $3)
	`, int64(account.ID), roleID, int64(actorID)); err != nil {
		return domain.StaffAccount{}, mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.account.create', 'staff_account', $2,
		        jsonb_build_object('role_code', $3::text, 'email', $4::text, 'must_change_password', TRUE))
	`, int64(actorID), int64(account.ID), roleCode, email); err != nil {
		return domain.StaffAccount{}, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffAccount{}, mapIdentityDBError(err)
	}
	account.Roles = []domain.StaffRole{params.InitialRole}
	return account, nil
}

func (r *StaffAccounts) SetStaffAccountStatus(
	ctx context.Context,
	actorID, targetID domain.StaffID,
	status domain.AccountStatus,
) error {
	if !r.available() || !actorID.Valid() || !targetID.Valid() ||
		actorID == targetID || (status != domain.AccountStatusActive && status != domain.AccountStatusInactive) {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	adminRoleID, err := lockAdministratorRoleTx(ctx, tx)
	if err != nil {
		return err
	}
	if err := requireActiveAdministratorTx(ctx, tx, actorID, adminRoleID); err != nil {
		return err
	}
	var oldStatus string
	if err := tx.QueryRow(ctx, "SELECT account_status FROM staff_accounts WHERE id = $1 FOR UPDATE", int64(targetID)).Scan(&oldStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapIdentityDBError(err)
	}
	if oldStatus == string(status) {
		return nil
	}
	var targetIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_role_assignments
			WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL
		)
	`, int64(targetID), adminRoleID).Scan(&targetIsAdmin); err != nil {
		return mapIdentityDBError(err)
	}
	if targetIsAdmin && oldStatus == string(domain.AccountStatusActive) && status == domain.AccountStatusInactive {
		var activeAdmins int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM staff_role_assignments assignment
			JOIN staff_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1 AND assignment.revoked_at IS NULL
			  AND account.account_status = 'active'
		`, adminRoleID).Scan(&activeAdmins); err != nil {
			return mapIdentityDBError(err)
		}
		if activeAdmins <= 1 {
			return domain.ErrInvalidState
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET account_status = $2, auth_version = auth_version + 1,
		    mfa_challenge_last_issued_at = NULL, updated_at = now()
		WHERE id = $1
	`, int64(targetID), string(status)); err != nil {
		return mapIdentityDBError(err)
	}
	var cancelledRotations int64
	if status != domain.AccountStatusActive {
		if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", int64(targetID)); err != nil {
			return mapIdentityDBError(err)
		}
		cancelledRotations, err = cancelPendingStaffMFADeviceRotationsTx(ctx, tx, targetID)
		if err != nil {
			return err
		}
	}
	sessionTag, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", int64(targetID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.account.status_change', 'staff_account', $2,
		        jsonb_build_object('from', $3::text, 'to', $4::text, 'sessions_revoked', $5::bigint,
		          'pending_mfa_rotations_cancelled', $6::bigint))
	`, int64(actorID), int64(targetID), oldStatus, string(status), sessionTag.RowsAffected(), cancelledRotations); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func (r *StaffAccounts) ResetStaffPassword(ctx context.Context, actorID, targetID domain.StaffID, passwordHash string) error {
	if !r.available() || !actorID.Valid() || !targetID.Valid() || actorID == targetID || passwordHash == "" {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	adminRoleID, err := lockAdministratorRoleTx(ctx, tx)
	if err != nil {
		return err
	}
	if err := requireActiveAdministratorTx(ctx, tx, actorID, adminRoleID); err != nil {
		return err
	}
	var targetStatus string
	if err := tx.QueryRow(ctx, "SELECT account_status FROM staff_accounts WHERE id = $1 FOR UPDATE", int64(targetID)).Scan(&targetStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return mapIdentityDBError(err)
	}
	if targetStatus != string(domain.AccountStatusActive) {
		return domain.ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET password_hash = $2, must_change_password = TRUE,
		    auth_version = auth_version + 1, mfa_challenge_last_issued_at = NULL,
		    updated_at = now()
		WHERE id = $1
	`, int64(targetID), passwordHash); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", int64(targetID)); err != nil {
		return mapIdentityDBError(err)
	}
	cancelledRotations, err := cancelPendingStaffMFADeviceRotationsTx(ctx, tx, targetID)
	if err != nil {
		return err
	}
	sessions, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", int64(targetID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.password.reset', 'staff_account', $2,
		        jsonb_build_object('must_change_password', TRUE, 'sessions_revoked', TRUE,
		          'sessions_revoked_count', $3::bigint, 'pending_mfa_rotations_cancelled', $4::bigint))
	`, int64(actorID), int64(targetID), sessions.RowsAffected(), cancelledRotations); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func (r *StaffAccounts) ResetStaffMFA(ctx context.Context, command domain.StaffMFAReset) error {
	if !r.available() || !command.ActorID.Valid() || !command.TargetID.Valid() ||
		command.ActorID == command.TargetID || command.ActorSessionTokenHash == ([32]byte{}) ||
		command.ExpectedActorAuthVersion <= 0 {
		return domain.ErrInvalidInput
	}
	confirmationEmail := strings.ToLower(strings.TrimSpace(command.ConfirmationEmail))
	reason := strings.TrimSpace(command.Reason)
	if confirmationEmail == "" || len(confirmationEmail) > 254 ||
		reason == "" || utf8.RuneCountInString(reason) < 10 ||
		utf8.RuneCountInString(reason) > 500 || !utf8.ValidString(reason) ||
		strings.ContainsAny(reason, "\r\n\t") {
		return domain.ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	adminRoleID, err := lockAdministratorRoleTx(ctx, tx)
	if err != nil {
		return err
	}
	var authenticatedActorID int64
	err = tx.QueryRow(ctx, `
		SELECT actor.id
		FROM staff_accounts actor
		JOIN staff_role_assignments assignment
		  ON assignment.staff_id = actor.id AND assignment.role_id = $2 AND assignment.revoked_at IS NULL
		JOIN staff_sessions actor_session
		  ON actor_session.staff_id = actor.id
		 AND actor_session.token_hash = $3
		 AND actor_session.revoked_at IS NULL
		 AND actor_session.expires_at > now()
		 AND actor_session.mfa_verified_at > now() - INTERVAL '5 minutes'
		 AND actor_session.last_seen_at > now() - INTERVAL '15 minutes'
		WHERE actor.id = $1 AND actor.account_status = 'active'
		  AND actor.auth_version = $4 AND actor.mfa_enabled = TRUE
		  AND actor.mfa_secret_ciphertext IS NOT NULL
		FOR SHARE OF actor, assignment, actor_session
	`, int64(command.ActorID), adminRoleID, command.ActorSessionTokenHash[:], command.ExpectedActorAuthVersion).Scan(&authenticatedActorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrInvalidState
	}
	if err != nil {
		return mapIdentityDBError(err)
	}
	var recentlyReset bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM audit_events
			WHERE actor_staff_id = $1 AND action = 'staff.mfa.reset'
			  AND created_at > now() - INTERVAL '60 seconds'
		)
	`, int64(command.ActorID)).Scan(&recentlyReset); err != nil {
		return mapIdentityDBError(err)
	}
	if recentlyReset {
		return domain.ErrRateLimited
	}
	var targetEmail, targetStatus string
	var targetMFAEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT email, account_status, mfa_enabled FROM staff_accounts WHERE id = $1 FOR UPDATE
	`, int64(command.TargetID)).Scan(&targetEmail, &targetStatus, &targetMFAEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapIdentityDBError(err)
	}
	if targetStatus != string(domain.AccountStatusActive) || !targetMFAEnabled {
		return domain.ErrInvalidState
	}
	if targetEmail == "" || !strings.EqualFold(targetEmail, confirmationEmail) {
		return domain.ErrInvalidInput
	}
	var targetIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM staff_role_assignments WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL)
	`, int64(command.TargetID), adminRoleID).Scan(&targetIsAdmin); err != nil {
		return mapIdentityDBError(err)
	}
	if targetIsAdmin {
		var enabledAdmins int
		if err := tx.QueryRow(ctx, `
			SELECT count(*)
			FROM staff_role_assignments assignment
			JOIN staff_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1 AND assignment.revoked_at IS NULL
			  AND account.account_status = 'active' AND account.mfa_enabled = TRUE
			  AND account.mfa_secret_ciphertext IS NOT NULL
		`, adminRoleID).Scan(&enabledAdmins); err != nil {
			return mapIdentityDBError(err)
		}
		if enabledAdmins <= 1 {
			return domain.ErrInvalidState
		}
	}
	rotationTag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'cancelled', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE staff_id = $1 AND status = 'pending'
	`, int64(command.TargetID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	recoveryTag, err := tx.Exec(ctx, "DELETE FROM staff_mfa_recovery_codes WHERE staff_id = $1", int64(command.TargetID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	challengeTag, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", int64(command.TargetID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_enabled = FALSE, mfa_secret_ciphertext = NULL, mfa_enabled_at = NULL,
		    mfa_recovery_codes_rotated_at = NULL, mfa_last_counter = -1,
		    auth_version = auth_version + 1, mfa_challenge_last_issued_at = NULL,
		    mfa_last_reset_at = now(), mfa_last_reset_by_staff_id = $2,
		    mfa_last_reset_reason = $3, updated_at = now()
		WHERE id = $1 AND account_status = 'active' AND mfa_enabled = TRUE
	`, int64(command.TargetID), int64(command.ActorID), reason)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrInvalidState
	}
	sessionTag, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", int64(command.TargetID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.reset', 'staff_account', $2,
		        jsonb_build_object(
		          'reason', $3::text, 'totp_secret_deleted', TRUE, 'totp_counter_reset', TRUE,
		          'sessions_revoked', $4::bigint, 'recovery_codes_deleted', $5::bigint,
		          'challenges_invalidated', $6::bigint, 'pending_rotations_invalidated', $7::bigint
		        ))
	`, int64(command.ActorID), int64(command.TargetID), reason, sessionTag.RowsAffected(),
		recoveryTag.RowsAffected(), challengeTag.RowsAffected(), rotationTag.RowsAffected()); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

type StaffCredentials struct {
	pool *pgxpool.Pool
}

func NewStaffCredentials(pool *pgxpool.Pool) *StaffCredentials {
	return &StaffCredentials{pool: pool}
}

var _ ports.StaffCredentialRepository = (*StaffCredentials)(nil)

func (r *StaffCredentials) GetCredentialsByEmail(ctx context.Context, email string) (domain.StaffCredentials, error) {
	if r == nil || r.pool == nil {
		return domain.StaffCredentials{}, domain.ErrInvalidState
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return domain.StaffCredentials{}, domain.ErrInvalidInput
	}
	rows, err := r.pool.Query(ctx, `
		SELECT account.id, account.display_name, account.email, account.password_hash,
		       account.account_status, account.must_change_password, account.mfa_enabled,
		       account.auth_version,
		       ARRAY(
		         SELECT DISTINCT role.role_code
		         FROM staff_role_assignments assignment
		         JOIN staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = account.id AND assignment.revoked_at IS NULL
		         ORDER BY role.role_code
		       )
		FROM staff_accounts account
		WHERE lower(account.email) = lower($1)
		LIMIT 2
	`, email)
	if err != nil {
		return domain.StaffCredentials{}, mapIdentityDBError(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return domain.StaffCredentials{}, mapIdentityDBError(err)
		}
		return domain.StaffCredentials{}, domain.ErrNotFound
	}
	var credentials domain.StaffCredentials
	if err := rows.Scan(&credentials.ID, &credentials.DisplayName, &credentials.Email,
		&credentials.PasswordHash, &credentials.Status, &credentials.MustChangePassword,
		&credentials.MFAEnabled, &credentials.AuthVersion, &credentials.Roles); err != nil {
		return domain.StaffCredentials{}, mapIdentityDBError(err)
	}
	if rows.Next() {
		return domain.StaffCredentials{}, domain.ErrInvalidInput
	}
	if err := rows.Err(); err != nil {
		return domain.StaffCredentials{}, mapIdentityDBError(err)
	}
	return credentials, nil
}

func (r *StaffCredentials) GetCredentialsByID(ctx context.Context, staffID domain.StaffID) (domain.StaffCredentials, error) {
	if r == nil || r.pool == nil || !staffID.Valid() {
		return domain.StaffCredentials{}, domain.ErrInvalidInput
	}
	var credentials domain.StaffCredentials
	err := r.pool.QueryRow(ctx, `
		SELECT account.id, account.display_name, account.email, account.password_hash,
		       account.account_status, account.must_change_password, account.mfa_enabled,
		       account.auth_version,
		       ARRAY(
		         SELECT DISTINCT role.role_code
		         FROM staff_role_assignments assignment
		         JOIN staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = account.id AND assignment.revoked_at IS NULL
		         ORDER BY role.role_code
		       )
		FROM staff_accounts account WHERE account.id = $1
	`, int64(staffID)).Scan(&credentials.ID, &credentials.DisplayName, &credentials.Email,
		&credentials.PasswordHash, &credentials.Status, &credentials.MustChangePassword,
		&credentials.MFAEnabled, &credentials.AuthVersion, &credentials.Roles)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffCredentials{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StaffCredentials{}, mapIdentityDBError(err)
	}
	return credentials, nil
}

func (r *StaffCredentials) UpdatePasswordAndRevokeSessions(ctx context.Context, staffID domain.StaffID, passwordHash string) error {
	if r == nil || r.pool == nil || !staffID.Valid() || passwordHash == "" {
		return domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET password_hash = $2, must_change_password = FALSE,
		    auth_version = auth_version + 1, mfa_challenge_last_issued_at = NULL,
		    updated_at = now()
		WHERE id = $1 AND account_status = 'active'
	`, int64(staffID), passwordHash)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	if _, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", int64(staffID)); err != nil {
		return mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", int64(staffID)); err != nil {
		return mapIdentityDBError(err)
	}
	cancelled, err := cancelPendingStaffMFADeviceRotationsTx(ctx, tx, staffID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.password.change', 'staff_account', $1,
		        jsonb_build_object('sessions_revoked', TRUE, 'pending_mfa_rotations_cancelled', $2::bigint))
	`, int64(staffID), cancelled); err != nil {
		return mapIdentityDBError(err)
	}
	return mapIdentityDBError(tx.Commit(ctx))
}

func lockAdministratorRoleTx(ctx context.Context, tx pgx.Tx) (int64, error) {
	var roleID int64
	err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator' FOR UPDATE").Scan(&roleID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrInvalidState
	}
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	return roleID, nil
}

func requireActiveAdministratorTx(ctx context.Context, tx pgx.Tx, actorID domain.StaffID, adminRoleID int64) error {
	var isAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_role_assignments assignment
			JOIN staff_accounts actor ON actor.id = assignment.staff_id
			WHERE assignment.staff_id = $1 AND assignment.role_id = $2
			  AND assignment.revoked_at IS NULL AND actor.account_status = 'active'
		)
	`, int64(actorID), adminRoleID).Scan(&isAdmin); err != nil {
		return mapIdentityDBError(err)
	}
	if !isAdmin {
		return domain.ErrInvalidState
	}
	return nil
}
