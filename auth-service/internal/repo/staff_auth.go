package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffAuthRepository reads staff credentials and persists server-side sessions.
type StaffAuthRepository struct {
	pool pgxDatabase
}

func NewStaffAuthRepository(pool *pgxpool.Pool) *StaffAuthRepository {
	if pool == nil {
		return &StaffAuthRepository{pool: unavailablePool{cause: ErrDatabaseUnavailable}}
	}
	return &StaffAuthRepository{pool: pool}
}

// GetCredentialsByEmail returns only the fields required to verify a login.
// If legacy data contains case-insensitive duplicate emails, authentication fails closed.
func (r *StaffAuthRepository) GetCredentialsByEmail(ctx context.Context, email string) (domain.StaffCredentials, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return domain.StaffCredentials{}, ErrInvalidInput
	}

	rows, err := r.pool.Query(ctx, `
		SELECT account.id, ''::text, account.login_email, account.password_hash,
		       account.auth_status, account.must_change_password, account.mfa_enabled,
		       account.auth_version, account.authorization_revision,
		       ARRAY(
		           SELECT DISTINCT role.role_code
		           FROM auth.staff_role_assignments assignment
		           JOIN auth.staff_roles role ON role.id = assignment.role_id
		           WHERE assignment.staff_id = account.id AND assignment.revoked_at IS NULL
		           ORDER BY role.role_code
		       ),
		       ARRAY(
		           SELECT DISTINCT permission.permission_code
		           FROM auth.staff_role_assignments assignment
		           JOIN auth.staff_role_permissions role_permission ON role_permission.role_id = assignment.role_id
		           JOIN auth.staff_permissions permission ON permission.id = role_permission.permission_id
		           WHERE assignment.staff_id = account.id AND assignment.revoked_at IS NULL
		           ORDER BY permission.permission_code
		       )
		FROM auth.staff_auth_accounts account
		WHERE lower(account.login_email) = lower($1)
		LIMIT 2
	`, email)
	if err != nil {
		return domain.StaffCredentials{}, mapDatabaseError("получить учетные данные сотрудника", err)
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return domain.StaffCredentials{}, mapDatabaseError("прочитать учетные данные сотрудника", err)
		}
		return domain.StaffCredentials{}, ErrNotFound
	}

	var credentials domain.StaffCredentials
	if err := rows.Scan(
		&credentials.ID, &credentials.DisplayName, &credentials.Email,
		&credentials.PasswordHash, &credentials.AccountStatus,
		&credentials.MustChangePassword, &credentials.MFAEnabled, &credentials.AuthVersion, &credentials.AuthorizationRevision, &credentials.Roles, &credentials.Permissions,
	); err != nil {
		return domain.StaffCredentials{}, mapDatabaseError("прочитать учетные данные сотрудника", err)
	}
	if rows.Next() {
		return domain.StaffCredentials{}, ErrInvalidInput
	}
	if err := rows.Err(); err != nil {
		return domain.StaffCredentials{}, mapDatabaseError("прочитать учетные данные сотрудника", err)
	}
	return credentials, nil
}

// GetCredentialsByID returns credentials for an authenticated staff account.
func (r *StaffAuthRepository) GetCredentialsByID(ctx context.Context, staffID int64) (domain.StaffCredentials, error) {
	if staffID <= 0 {
		return domain.StaffCredentials{}, ErrInvalidInput
	}
	var credentials domain.StaffCredentials
	err := r.pool.QueryRow(ctx, `
		SELECT account.id, ''::text, account.login_email, account.password_hash,
		       account.auth_status, account.must_change_password, account.mfa_enabled,
		       account.auth_version, account.authorization_revision,
		       ARRAY(
		           SELECT DISTINCT role.role_code
		           FROM auth.staff_role_assignments assignment
		           JOIN auth.staff_roles role ON role.id = assignment.role_id
		           WHERE assignment.staff_id = account.id AND assignment.revoked_at IS NULL
		           ORDER BY role.role_code
		       ),
		       ARRAY(
		           SELECT DISTINCT permission.permission_code
		           FROM auth.staff_role_assignments assignment
		           JOIN auth.staff_role_permissions role_permission ON role_permission.role_id = assignment.role_id
		           JOIN auth.staff_permissions permission ON permission.id = role_permission.permission_id
		           WHERE assignment.staff_id = account.id AND assignment.revoked_at IS NULL
		           ORDER BY permission.permission_code
		       )
		FROM auth.staff_auth_accounts account
		WHERE account.id = $1
	`, staffID).Scan(
		&credentials.ID, &credentials.DisplayName, &credentials.Email,
		&credentials.PasswordHash, &credentials.AccountStatus,
		&credentials.MustChangePassword, &credentials.MFAEnabled, &credentials.AuthVersion,
		&credentials.AuthorizationRevision, &credentials.Roles, &credentials.Permissions,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffCredentials{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffCredentials{}, mapDatabaseError("получить учётные данные сотрудника по ID", err)
	}
	return credentials, nil
}

// UpdatePasswordAndRevokeSessions changes the password and invalidates sessions atomically.
func (r *StaffAuthRepository) UpdatePasswordAndRevokeSessions(ctx context.Context, staffID int64, passwordHash string) error {
	if staffID <= 0 || passwordHash == "" {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать смену пароля сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE auth.staff_auth_accounts
		SET password_hash = $2,
		    must_change_password = FALSE,
		    auth_version = auth_version + 1,
		    mfa_challenge_last_issued_at = NULL,
		    updated_at = now()
		WHERE id = $1 AND auth_status = 'active'
	`, staffID, passwordHash)
	if err != nil {
		return mapDatabaseError("сохранить новый пароль сотрудника", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, "UPDATE auth.staff_sessions SET revoked_at = now() WHERE staff_id = $1 AND revoked_at IS NULL", staffID); err != nil {
		return mapDatabaseError("отозвать сессии после смены пароля", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM auth.staff_mfa_challenges WHERE staff_id = $1", staffID); err != nil {
		return mapDatabaseError("инвалидировать MFA challenges после смены пароля", err)
	}
	cancelledRotations, err := cancelPendingStaffMFADeviceRotationsTx(ctx, tx, staffID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.password.change', 'staff_account', $1::bigint::text, jsonb_build_object('sessions_revoked', TRUE, 'pending_mfa_rotations_cancelled', $2::bigint))
	`, staffID, cancelledRotations); err != nil {
		return mapDatabaseError("записать аудит смены пароля", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать смену пароля сотрудника", err)
	}
	return nil
}

// CreateSession persists only token digests; raw tokens must never be stored.
func (r *StaffAuthRepository) CreateSession(ctx context.Context, session domain.StaffSession) error {
	if session.StaffID <= 0 || session.ExpiresAt.IsZero() || !session.ExpiresAt.After(time.Now()) {
		return ErrInvalidInput
	}
	const query = `
		INSERT INTO auth.staff_sessions
			(staff_id, token_hash, csrf_token_hash, expires_at, user_agent, ip_address)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, '')::inet)
	`
	_, err := r.pool.Exec(ctx, query,
		session.StaffID, session.TokenHash[:], session.CSRFTokenHash[:], session.ExpiresAt,
		session.UserAgent, session.IPAddress,
	)
	if err != nil {
		return mapDatabaseError("создать сессию сотрудника", err)
	}
	return nil
}

// GetActiveSessionByTokenHash validates a session token digest and returns its staff identity.
// Expired/revoked sessions and sessions belonging to non-active accounts are indistinguishable
// from unknown sessions. Only the supplied digest is queried; raw tokens are never persisted.
func (r *StaffAuthRepository) GetActiveSessionByTokenHash(
	ctx context.Context,
	tokenHash [32]byte,
) (domain.StaffSessionIdentity, error) {
	var identity domain.StaffSessionIdentity
	var csrfHash []byte

	err := r.pool.QueryRow(ctx, `
		SELECT s.staff_id, ''::text, a.login_email, s.csrf_token_hash,
			s.expires_at, s.last_seen_at, a.must_change_password,
			a.authorization_revision,
			(s.mfa_verified_at IS NOT NULL),
			ARRAY(
				SELECT DISTINCT role.role_code
				FROM auth.staff_role_assignments assignment
				JOIN auth.staff_roles role ON role.id = assignment.role_id
				WHERE assignment.staff_id = s.staff_id
					AND assignment.revoked_at IS NULL
				ORDER BY role.role_code
			) AS active_roles,
			ARRAY(
				SELECT DISTINCT permission.permission_code
				FROM auth.staff_role_assignments assignment
				JOIN auth.staff_role_permissions role_permission ON role_permission.role_id = assignment.role_id
				JOIN auth.staff_permissions permission ON permission.id = role_permission.permission_id
				WHERE assignment.staff_id = s.staff_id
					AND assignment.revoked_at IS NULL
				ORDER BY permission.permission_code
			) AS active_permissions
		FROM auth.staff_sessions AS s
		JOIN auth.staff_auth_accounts AS a ON a.id = s.staff_id
		WHERE s.token_hash = $1
			AND s.revoked_at IS NULL
			AND s.expires_at > now()
			AND s.mfa_verified_at IS NOT NULL
			AND a.auth_status = 'active'
			AND a.login_email IS NOT NULL
			AND length(btrim(a.login_email)) > 0
	`, tokenHash[:]).Scan(
		&identity.StaffID,
		&identity.DisplayName,
		&identity.Email,
		&csrfHash,
		&identity.ExpiresAt,
		&identity.LastSeenAt,
		&identity.MustChangePassword,
		&identity.AuthorizationRevision,
		&identity.MFAAuthenticated,
		&identity.Roles,
		&identity.Permissions,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffSessionIdentity{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffSessionIdentity{}, mapDatabaseError("проверить сессию сотрудника", err)
	}
	if len(csrfHash) != len(identity.CSRFTokenHash) {
		return domain.StaffSessionIdentity{}, fmt.Errorf("проверить сессию сотрудника: некорректная длина хеша CSRF-токена")
	}
	copy(identity.CSRFTokenHash[:], csrfHash)
	return identity, nil
}

// TouchSessionByTokenHash refreshes last_seen_at only for a still-active,
// non-idle session. An expired idle session cannot be revived by a later request.
func (r *StaffAuthRepository) TouchSessionByTokenHash(ctx context.Context, tokenHash [32]byte, idleTimeout time.Duration) error {
	if idleTimeout <= 0 || idleTimeout > 24*time.Hour {
		return domain.ErrInvalidInput
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE auth.staff_sessions AS s
		SET last_seen_at = now()
		FROM auth.staff_auth_accounts AS a
		WHERE a.id = s.staff_id
			AND s.token_hash = $1
			AND s.revoked_at IS NULL
			AND s.expires_at > now()
			AND s.mfa_verified_at IS NOT NULL
			AND s.last_seen_at > now() - ($2 * INTERVAL '1 second')
			AND a.auth_status = 'active'
	`, tokenHash[:], idleTimeout.Seconds())
	if err != nil {
		return mapDatabaseError("обновить активность сессии сотрудника", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return nil
}

// RevokeSessionByTokenHash invalidates a session without requiring the caller
// to know whether the token exists. Repeated logout calls are intentionally idempotent.
func (r *StaffAuthRepository) RevokeSessionByTokenHash(ctx context.Context, tokenHash [32]byte) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE auth.staff_sessions
		SET revoked_at = now()
		WHERE token_hash = $1
			AND revoked_at IS NULL
	`, tokenHash[:])
	if err != nil {
		return mapDatabaseError("отозвать сессию сотрудника", err)
	}
	return nil
}

// ListActiveSessions returns only the caller's unrevoked, unexpired sessions
// within their role-specific idle timeout. The current row is marked by digest.
func (r *StaffAuthRepository) ListActiveSessions(
	ctx context.Context,
	staffID int64,
	currentTokenHash [32]byte,
	idleTimeout time.Duration,
) ([]domain.StaffSessionInfo, error) {
	if staffID <= 0 || idleTimeout <= 0 || idleTimeout > 24*time.Hour {
		return nil, ErrInvalidInput
	}
	rows, err := r.pool.Query(ctx, `
		SELECT s.id, COALESCE(s.user_agent, ''), COALESCE(host(s.ip_address), ''),
		       s.created_at, s.last_seen_at, s.expires_at,
		       (s.token_hash = $2) AS is_current
		FROM auth.staff_sessions AS s
		WHERE s.staff_id = $1
		  AND EXISTS (
			SELECT 1 FROM auth.staff_sessions AS current_session
			WHERE current_session.staff_id = $1
			  AND current_session.token_hash = $2
			  AND current_session.revoked_at IS NULL
			  AND current_session.expires_at > now()
			  AND current_session.mfa_verified_at IS NOT NULL
		  AND current_session.last_seen_at > now() - ($3 * INTERVAL '1 second')
		  )
		  AND s.revoked_at IS NULL
		  AND s.expires_at > now()
		  AND s.mfa_verified_at IS NOT NULL
		  AND s.last_seen_at > now() - ($3 * INTERVAL '1 second')
		ORDER BY (s.token_hash = $2) DESC, s.last_seen_at DESC, s.id DESC
	`, staffID, currentTokenHash[:], idleTimeout.Seconds())
	if err != nil {
		return nil, mapDatabaseError("получить активные сессии сотрудника", err)
	}
	defer rows.Close()

	sessions := make([]domain.StaffSessionInfo, 0)
	for rows.Next() {
		var session domain.StaffSessionInfo
		if err := rows.Scan(
			&session.ID, &session.UserAgent, &session.IPAddress,
			&session.CreatedAt, &session.LastSeenAt, &session.ExpiresAt, &session.IsCurrent,
		); err != nil {
			return nil, mapDatabaseError("прочитать активную сессию сотрудника", err)
		}
		sessions = append(sessions, session)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти активные сессии сотрудника", err)
	}
	return sessions, nil
}

// RevokeSessionByID revokes one active session only when it belongs to staffID.
// The update and its audit event are committed atomically. The boolean reports
// whether the revoked row was the currently authenticated session.
func (r *StaffAuthRepository) RevokeSessionByID(
	ctx context.Context,
	staffID, sessionID int64,
	currentTokenHash [32]byte,
) (bool, error) {
	if staffID <= 0 || sessionID <= 0 {
		return false, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, mapDatabaseError("начать отзыв сессии сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentSessionID int64
	err = tx.QueryRow(ctx, `
		SELECT id FROM auth.staff_sessions
		WHERE staff_id = $1 AND token_hash = $2
		  AND revoked_at IS NULL AND expires_at > now()
		  AND mfa_verified_at IS NOT NULL
		FOR UPDATE
	`, staffID, currentTokenHash[:]).Scan(&currentSessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, mapDatabaseError("проверить текущую сессию перед отзывом", err)
	}

	var wasCurrent bool
	err = tx.QueryRow(ctx, `
		UPDATE auth.staff_sessions
		SET revoked_at = now()
		WHERE id = $1 AND staff_id = $2
		  AND revoked_at IS NULL AND expires_at > now()
		RETURNING token_hash = $3
	`, sessionID, staffID, currentTokenHash[:]).Scan(&wasCurrent)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, mapDatabaseError("отозвать указанную сессию сотрудника", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.session.revoke', 'staff_session', $2::bigint::text,
		        jsonb_build_object('was_current', $3::boolean))
	`, staffID, sessionID, wasCurrent); err != nil {
		return false, mapDatabaseError("записать отзыв сессии сотрудника", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, mapDatabaseError("зафиксировать отзыв сессии сотрудника", err)
	}
	return wasCurrent, nil
}

// RevokeOtherSessions preserves the authenticated row and revokes every other
// currently active session in one transaction. Locking the current row makes
// the operation fail closed if it was concurrently revoked.
func (r *StaffAuthRepository) RevokeOtherSessions(
	ctx context.Context,
	staffID int64,
	currentTokenHash [32]byte,
) (int64, error) {
	if staffID <= 0 {
		return 0, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, mapDatabaseError("начать завершение остальных сессий сотрудника", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentSessionID int64
	err = tx.QueryRow(ctx, `
		SELECT id FROM auth.staff_sessions
		WHERE staff_id = $1 AND token_hash = $2
		  AND revoked_at IS NULL AND expires_at > now()
		  AND mfa_verified_at IS NOT NULL
		FOR UPDATE
	`, staffID, currentTokenHash[:]).Scan(&currentSessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, mapDatabaseError("проверить текущую сессию сотрудника", err)
	}

	tag, err := tx.Exec(ctx, `
		UPDATE auth.staff_sessions
		SET revoked_at = now()
		WHERE staff_id = $1 AND token_hash <> $2
		  AND revoked_at IS NULL AND expires_at > now()
	`, staffID, currentTokenHash[:])
	if err != nil {
		return 0, mapDatabaseError("завершить остальные сессии сотрудника", err)
	}
	revokedCount := tag.RowsAffected()
	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.security_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.sessions.revoke_others', 'staff_account', $1::bigint::text,
		        jsonb_build_object('sessions_revoked', $2::bigint))
	`, staffID, revokedCount); err != nil {
		return 0, mapDatabaseError("записать завершение остальных сессий сотрудника", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapDatabaseError("зафиксировать завершение остальных сессий сотрудника", err)
	}
	return revokedCount, nil
}
