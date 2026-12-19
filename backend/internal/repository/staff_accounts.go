package repository

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffManagementRepository выполняет операции управления сотрудниками и назначениями в PostgreSQL.
type StaffManagementRepository struct {
	pool            *pgxpool.Pool
	referralHMACKey []byte
}

var _ interface {
	ListStaffAccounts(context.Context, int64) ([]domain.StaffAccountSummary, error)
	CreateStaffAccount(context.Context, int64, string, string, string, string) (domain.StaffAccountSummary, error)
	ListStudentsForStaff(context.Context, int64) ([]domain.AdminStudent, error)
	AssignStudentCurator(context.Context, int64, int64, int64) error
	EndStudentCuratorAssignment(context.Context, int64, int64) error
	SetStaffAccountStatus(context.Context, int64, int64, string) error
	ResetStaffPassword(context.Context, int64, int64, string) error
	ResetStaffMFA(context.Context, int64, int64, [32]byte, int64, string, string) error
} = (*StaffManagementRepository)(nil)

func NewStaffManagementRepository(pool *pgxpool.Pool) *StaffManagementRepository {
	return &StaffManagementRepository{pool: pool}
}

// NewStaffManagementRepositoryWithReferralHMACKey enables compatibility with
// legacy referral links without keeping their bearer codes in PostgreSQL.
func NewStaffManagementRepositoryWithReferralHMACKey(
	pool *pgxpool.Pool,
	referralHMACKey []byte,
) (*StaffManagementRepository, error) {
	if pool == nil || len(referralHMACKey) != 32 {
		return nil, ErrInvalidInput
	}
	return &StaffManagementRepository{
		pool:            pool,
		referralHMACKey: append([]byte(nil), referralHMACKey...),
	}, nil
}

func (r *StaffManagementRepository) ListStaffAccounts(ctx context.Context, actorID int64) ([]domain.StaffAccountSummary, error) {
	if actorID <= 0 {
		return nil, ErrInvalidInput
	}
	var isAdmin bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_role_assignments assignment
			JOIN staff_roles role ON role.id = assignment.role_id
			JOIN staff_accounts actor ON actor.id = assignment.staff_id
			WHERE assignment.staff_id = $1 AND assignment.revoked_at IS NULL
			  AND role.role_code = 'administrator' AND actor.account_status = 'active'
		)
	`, actorID).Scan(&isAdmin); err != nil {
		return nil, mapDatabaseError("проверить полномочия для списка сотрудников", err)
	}
	if !isAdmin {
		return nil, ErrInvalidState
	}

	return r.listStaffAccountsForCurrentAdmin(ctx, actorID)
}

func (r *StaffManagementRepository) listStaffAccountsForCurrentAdmin(ctx context.Context, actorID int64) ([]domain.StaffAccountSummary, error) {
	if actorID <= 0 {
		return nil, ErrInvalidInput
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
	`, actorID)
	if err != nil {
		return nil, mapDatabaseError("получить список сотрудников", err)
	}
	defer rows.Close()

	accounts := make([]domain.StaffAccountSummary, 0)
	for rows.Next() {
		var account domain.StaffAccountSummary
		var mfaLastResetAt pgtype.Timestamptz
		var mfaLastResetBy pgtype.Text
		if err := rows.Scan(&account.ID, &account.DisplayName, &account.Email, &account.AccountStatus,
			&account.MustChangePassword, &account.CreatedAt, &account.MFAEnabled,
			&mfaLastResetAt, &mfaLastResetBy, &account.Roles); err != nil {
			return nil, mapDatabaseError("прочитать сотрудника", err)
		}
		if mfaLastResetAt.Valid {
			resetAt := mfaLastResetAt.Time
			account.MFALastResetAt = &resetAt
		}
		if mfaLastResetBy.Valid {
			resetBy := mfaLastResetBy.String
			account.MFALastResetByDisplayName = &resetBy
		}
		if account.Roles == nil {
			account.Roles = []string{}
		}
		accounts = append(accounts, account)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти список сотрудников", err)
	}
	return accounts, nil
}

// CreateStaffAccount создаёт аккаунт и назначение роли атомарно. Открытый пароль не попадает в БД.
func (r *StaffManagementRepository) CreateStaffAccount(ctx context.Context, actorID int64, displayName, email, passwordHash, roleCode string) (domain.StaffAccountSummary, error) {
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	if actorID <= 0 || displayName == "" || len(displayName) > 200 ||
		email == "" || len(email) > 254 || passwordHash == "" ||
		(roleCode != "administrator" && roleCode != "curator") {
		return domain.StaffAccountSummary{}, ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("начать создание сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var administratorRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&administratorRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.StaffAccountSummary{}, ErrInvalidState
		}
		return domain.StaffAccountSummary{}, mapDatabaseError("заблокировать роль администратора при создании сотрудника", err)
	}
	var actorIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_role_assignments assignment
			JOIN staff_accounts actor ON actor.id = assignment.staff_id
			WHERE assignment.staff_id = $1 AND assignment.role_id = $2
			  AND assignment.revoked_at IS NULL AND actor.account_status = 'active'
		)
	`, actorID, administratorRoleID).Scan(&actorIsAdmin); err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("проверить право создания сотрудника", err)
	}
	if !actorIsAdmin {
		return domain.StaffAccountSummary{}, ErrInvalidState
	}

	var roleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = $1", roleCode).Scan(&roleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.StaffAccountSummary{}, ErrInvalidInput
		}
		return domain.StaffAccountSummary{}, mapDatabaseError("найти роль нового сотрудника", err)
	}
	var account domain.StaffAccountSummary
	err = tx.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, password_hash, account_status, must_change_password)
		VALUES ($1, $2, $3, 'active', TRUE)
		RETURNING id, display_name, email, account_status, must_change_password, created_at
	`, displayName, email, passwordHash).Scan(
		&account.ID, &account.DisplayName, &account.Email,
		&account.AccountStatus, &account.MustChangePassword, &account.CreatedAt,
	)
	if err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("создать учётную запись сотрудника", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id)
		VALUES ($1, $2, $3)
	`, account.ID, roleID, actorID); err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("назначить роль новому сотруднику", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.account.create', 'staff_account', $2,
		        jsonb_build_object('role_code', $3::text, 'email', $4::text, 'must_change_password', TRUE))
	`, actorID, account.ID, roleCode, email); err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("записать аудит создания сотрудника", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffAccountSummary{}, mapDatabaseError("зафиксировать создание сотрудника", err)
	}
	account.Roles = []string{roleCode}
	return account, nil
}

func (r *StaffManagementRepository) SetStaffAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if actorID <= 0 || targetID <= 0 || actorID == targetID || (status != "active" && status != "inactive") {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать изменение статуса сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var adminRoleID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidState
		}
		return mapDatabaseError("заблокировать роль администратора при смене статуса", err)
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
		return mapDatabaseError("проверить право изменения статуса сотрудника", err)
	}
	if !actorIsAdmin {
		return ErrInvalidState
	}

	var oldStatus string
	if err := tx.QueryRow(ctx, "SELECT account_status FROM staff_accounts WHERE id = $1 FOR UPDATE", targetID).Scan(&oldStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("получить статус сотрудника", err)
	}
	if oldStatus == status {
		return nil
	}

	var targetIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_role_assignments assignment
			WHERE assignment.staff_id = $1 AND assignment.role_id = $2 AND assignment.revoked_at IS NULL
		)
	`, targetID, adminRoleID).Scan(&targetIsAdmin); err != nil {
		return mapDatabaseError("проверить роль деактивируемого сотрудника", err)
	}
	if targetIsAdmin && oldStatus == "active" && status == "inactive" {
		var activeAdmins int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM staff_role_assignments assignment
			JOIN staff_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1 AND assignment.revoked_at IS NULL AND account.account_status = 'active'
		`, adminRoleID).Scan(&activeAdmins); err != nil {
			return mapDatabaseError("проверить оставшихся администраторов", err)
		}
		if activeAdmins <= 1 {
			return ErrInvalidState
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE staff_accounts
		SET account_status = $2,
		    auth_version = auth_version + 1,
		    mfa_challenge_last_issued_at = NULL,
		    updated_at = now()
		WHERE id = $1`, targetID, status); err != nil {
		return mapDatabaseError("обновить статус сотрудника", err)
	}
	var cancelledRotations int64
	if status != "active" {
		if _, err := tx.Exec(ctx, "DELETE FROM staff_mfa_challenges WHERE staff_id = $1", targetID); err != nil {
			return mapDatabaseError("инвалидировать MFA challenges после деактивации сотрудника", err)
		}
		cancelledRotations, err = cancelPendingStaffMFADeviceRotationsTx(ctx, tx, targetID)
		if err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", targetID); err != nil {
		return mapDatabaseError("отозвать сессии после смены статуса сотрудника", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.account.status_change', 'staff_account', $2,
		        jsonb_build_object('from', $3::text, 'to', $4::text, 'sessions_revoked', TRUE,
			'pending_mfa_rotations_cancelled', $5::bigint))
	`, actorID, targetID, oldStatus, status, cancelledRotations); err != nil {
		return mapDatabaseError("записать аудит изменения статуса сотрудника", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать статус сотрудника", err)
	}
	return nil
}

// ResetStaffMFA resets an employee's authenticator only from a live MFA-verified administrator session.
func (r *StaffManagementRepository) ResetStaffMFA(
	ctx context.Context,
	actorID, targetID int64,
	actorSessionHash [32]byte,
	expectedActorAuthVersion int64,
	confirmationEmail, reason string,
) error {
	confirmationEmail = strings.ToLower(strings.TrimSpace(confirmationEmail))
	reason = strings.TrimSpace(reason)
	var zeroHash [32]byte
	if actorID <= 0 || targetID <= 0 || actorID == targetID ||
		actorSessionHash == zeroHash || expectedActorAuthVersion <= 0 || confirmationEmail == "" ||
		len(confirmationEmail) > 254 || reason == "" || utf8.RuneCountInString(reason) < 10 ||
		utf8.RuneCountInString(reason) > 500 || !utf8.ValidString(reason) ||
		strings.ContainsAny(reason, "\r\n\t") {
		return ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать административный сброс MFA", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serializes resets so concurrent requests cannot disable the last usable administrator.
	var adminRoleID int64
	if err := tx.QueryRow(ctx,
		"SELECT id FROM staff_roles WHERE role_code = 'administrator'",
	).Scan(&adminRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidState
		}
		return mapDatabaseError("заблокировать роль администратора при сбросе MFA", err)
	}

	// Recheck role, credential version, active session and the fresh DB-backed MFA
	// verification timestamp inside the same transaction. last_seen_at below is
	// only an idle-session bound, not proof of recent MFA confirmation.
	var authenticatedActorID int64
	err = tx.QueryRow(ctx, `
		SELECT actor.id
		FROM staff_accounts actor
		JOIN staff_role_assignments assignment
		  ON assignment.staff_id = actor.id
		 AND assignment.role_id = $2
		 AND assignment.revoked_at IS NULL
		JOIN staff_sessions actor_session
		  ON actor_session.staff_id = actor.id
		 AND actor_session.token_hash = $3
		 AND actor_session.revoked_at IS NULL
		 AND actor_session.expires_at > now()
		 AND actor_session.mfa_verified_at > now() - INTERVAL '5 minutes'
		 AND actor_session.last_seen_at > now() - INTERVAL '15 minutes'
		WHERE actor.id = $1
		  AND actor.account_status = 'active'
		  AND actor.auth_version = $4
		  AND actor.mfa_enabled = TRUE
		  AND actor.mfa_secret_ciphertext IS NOT NULL
		FOR SHARE OF actor, assignment, actor_session
	`, actorID, adminRoleID, actorSessionHash[:], expectedActorAuthVersion).Scan(&authenticatedActorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidState
	}
	if err != nil {
		return mapDatabaseError("проверить MFA-сессию и полномочия администратора", err)
	}

	// A DB-backed cooldown applies across replicas and serializes with the role lock.
	var recentlyReset bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM audit_events
			WHERE actor_staff_id = $1
			  AND action = 'staff.mfa.reset'
			  AND created_at > now() - INTERVAL '60 seconds'
		)
	`, actorID).Scan(&recentlyReset); err != nil {
		return mapDatabaseError("проверить частоту административных сбросов MFA", err)
	}
	if recentlyReset {
		return domain.ErrRateLimited
	}

	var targetEmail, targetStatus string
	var targetMFAEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT email, account_status, mfa_enabled
		FROM staff_accounts
		WHERE id = $1
		FOR UPDATE
	`, targetID).Scan(&targetEmail, &targetStatus, &targetMFAEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("получить целевую учётную запись для сброса MFA", err)
	}
	if targetStatus != "active" || !targetMFAEnabled {
		return ErrInvalidState
	}
	if targetEmail == "" || !strings.EqualFold(targetEmail, confirmationEmail) {
		return ErrInvalidInput
	}

	var targetIsAdmin bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM staff_role_assignments
			WHERE staff_id = $1
			  AND role_id = $2
			  AND revoked_at IS NULL
		)
	`, targetID, adminRoleID).Scan(&targetIsAdmin); err != nil {
		return mapDatabaseError("проверить роль целевого сотрудника при сбросе MFA", err)
	}
	if targetIsAdmin {
		var enabledAdmins int
		if err := tx.QueryRow(ctx, `
			SELECT count(*)
			FROM staff_role_assignments assignment
			JOIN staff_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1
			  AND assignment.revoked_at IS NULL
			  AND account.account_status = 'active'
			  AND account.mfa_enabled = TRUE
			  AND account.mfa_secret_ciphertext IS NOT NULL
		`, adminRoleID).Scan(&enabledAdmins); err != nil {
			return mapDatabaseError("проверить оставшихся MFA-администраторов", err)
		}
		if enabledAdmins <= 1 {
			return ErrInvalidState
		}
	}

	rotationTag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'cancelled', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE staff_id = $1 AND status = 'pending'
	`, targetID)
	if err != nil {
		return mapDatabaseError("аннулировать незавершённые замены MFA-устройства", err)
	}
	recoveryTag, err := tx.Exec(ctx,
		"DELETE FROM staff_mfa_recovery_codes WHERE staff_id = $1", targetID,
	)
	if err != nil {
		return mapDatabaseError("удалить старые резервные коды MFA", err)
	}
	challengeTag, err := tx.Exec(ctx,
		"DELETE FROM staff_mfa_challenges WHERE staff_id = $1", targetID,
	)
	if err != nil {
		return mapDatabaseError("удалить старые MFA challenges", err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_enabled = FALSE,
		    mfa_secret_ciphertext = NULL,
		    mfa_enabled_at = NULL,
		    mfa_recovery_codes_rotated_at = NULL,
		    mfa_last_counter = -1,
		    auth_version = auth_version + 1,
		    mfa_challenge_last_issued_at = NULL,
		    mfa_last_reset_at = now(),
		    mfa_last_reset_by_staff_id = $2,
		    mfa_last_reset_reason = $3,
		    updated_at = now()
		WHERE id = $1
		  AND account_status = 'active'
		  AND mfa_enabled = TRUE
	`, targetID, actorID, reason)
	if err != nil {
		return mapDatabaseError("сбросить секрет MFA сотрудника", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalidState
	}
	sessionTag, err := tx.Exec(ctx, `
		UPDATE staff_sessions
		SET revoked_at = now()
		WHERE staff_id = $1 AND revoked_at IS NULL
	`, targetID)
	if err != nil {
		return mapDatabaseError("отозвать сессии после сброса MFA", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.mfa.reset', 'staff_account', $2,
			jsonb_build_object(
				'reason', $3::text,
				'totp_secret_deleted', TRUE,
				'totp_counter_reset', TRUE,
				'sessions_revoked', $4::bigint,
				'recovery_codes_deleted', $5::bigint,
				'challenges_invalidated', $6::bigint,
				'pending_rotations_invalidated', $7::bigint
			))
	`, actorID, targetID, reason, sessionTag.RowsAffected(),
		recoveryTag.RowsAffected(), challengeTag.RowsAffected(), rotationTag.RowsAffected()); err != nil {
		return mapDatabaseError("записать аудит административного сброса MFA", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать административный сброс MFA", err)
	}
	return nil
}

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
