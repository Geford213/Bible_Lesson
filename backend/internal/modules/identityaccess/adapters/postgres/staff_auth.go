package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffAuth owns staff-session and MFA persistence directly. Security-sensitive
// state transitions are implemented in this module adapter and committed in
// PostgreSQL transactions; no legacy repository is called.
type StaffAuth struct {
	pool *pgxpool.Pool
}

func NewStaffAuth(pool *pgxpool.Pool) *StaffAuth {
	return &StaffAuth{pool: pool}
}

var (
	_ ports.StaffSessionRepository = (*StaffAuth)(nil)
	_ ports.StaffMFARepository     = (*StaffAuth)(nil)
)

func (r *StaffAuth) CreateSession(ctx context.Context, session domain.StaffSession) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	return mapIdentityDBError(insertStaffSession(ctx, r.pool, session))
}

func insertStaffSession(ctx context.Context, pool *pgxpool.Pool, session domain.StaffSession) error {
	if !session.StaffID.Valid() || session.AuthVersion <= 0 ||
		session.ExpiresAt.IsZero() || !session.ExpiresAt.After(time.Now()) ||
		session.TokenHash == ([32]byte{}) || session.CSRFTokenHash == ([32]byte{}) {
		return domain.ErrInvalidInput
	}
	tag, err := pool.Exec(ctx, `
		INSERT INTO staff_sessions
			(staff_id, token_hash, csrf_token_hash, expires_at, mfa_verified_at, user_agent, ip_address)
		SELECT id, $2, $3, $4, now(), $5, NULLIF($6, '')::inet
		FROM staff_accounts
		WHERE id = $1 AND account_status = 'active'
		  AND mfa_enabled = TRUE AND mfa_secret_ciphertext IS NOT NULL
		  AND auth_version = $7
	`, int64(session.StaffID), session.TokenHash[:], session.CSRFTokenHash[:],
		session.ExpiresAt, session.UserAgent, session.IPAddress, session.AuthVersion)
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *StaffAuth) GetActiveSessionByTokenHash(
	ctx context.Context,
	tokenHash [32]byte,
) (domain.StaffPrincipal, time.Time, time.Time, [32]byte, error) {
	if !r.available() || tokenHash == ([32]byte{}) {
		return domain.StaffPrincipal{}, time.Time{}, time.Time{}, [32]byte{}, domain.ErrInvalidInput
	}
	var principal domain.StaffPrincipal
	var expiresAt, lastSeenAt time.Time
	var csrfHash []byte
	err := r.pool.QueryRow(ctx, `
		SELECT s.staff_id, a.display_name, a.email, s.csrf_token_hash,
		       s.expires_at, s.last_seen_at, a.must_change_password,
		       (s.mfa_verified_at IS NOT NULL),
		       ARRAY(
		         SELECT DISTINCT role.role_code
		         FROM staff_role_assignments assignment
		         JOIN staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = s.staff_id
		           AND assignment.revoked_at IS NULL
		         ORDER BY role.role_code
		       )
		FROM staff_sessions s
		JOIN staff_accounts a ON a.id = s.staff_id
		WHERE s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > now()
		  AND s.mfa_verified_at IS NOT NULL
		  AND a.account_status = 'active'
		  AND a.email IS NOT NULL
		  AND length(btrim(a.email)) > 0
	`, tokenHash[:]).Scan(
		&principal.ID, &principal.DisplayName, &principal.Email, &csrfHash,
		&expiresAt, &lastSeenAt, &principal.MustChangePassword, &principal.MFAAuthenticated,
		&principal.Roles,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffPrincipal{}, time.Time{}, time.Time{}, [32]byte{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StaffPrincipal{}, time.Time{}, time.Time{}, [32]byte{}, mapIdentityDBError(err)
	}
	var csrfTokenHash [32]byte
	if len(csrfHash) != len(csrfTokenHash) {
		return domain.StaffPrincipal{}, time.Time{}, time.Time{}, [32]byte{}, fmt.Errorf("invalid CSRF digest length")
	}
	copy(csrfTokenHash[:], csrfHash)
	return principal, expiresAt, lastSeenAt, csrfTokenHash, nil
}

func (r *StaffAuth) TouchSessionByTokenHash(ctx context.Context, tokenHash [32]byte, idleTimeout time.Duration) error {
	if !r.available() || tokenHash == ([32]byte{}) || idleTimeout <= 0 || idleTimeout > 24*time.Hour {
		return domain.ErrInvalidInput
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE staff_sessions s
		SET last_seen_at = now()
		FROM staff_accounts a
		WHERE a.id = s.staff_id
		  AND s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > now()
		  AND s.mfa_verified_at IS NOT NULL
		  AND s.last_seen_at > now() - ($2 * INTERVAL '1 second')
		  AND a.account_status = 'active'
	`, tokenHash[:], idleTimeout.Seconds())
	if err != nil {
		return mapIdentityDBError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *StaffAuth) RevokeSessionByTokenHash(ctx context.Context, tokenHash [32]byte) error {
	if !r.available() || tokenHash == ([32]byte{}) {
		return domain.ErrInvalidInput
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE staff_sessions SET revoked_at = now()
		WHERE token_hash = $1 AND revoked_at IS NULL
	`, tokenHash[:])
	return mapIdentityDBError(err)
}

func (r *StaffAuth) ListActiveSessions(
	ctx context.Context,
	staffID domain.StaffID,
	currentTokenHash [32]byte,
	idleTimeout time.Duration,
) ([]domain.StaffSessionInfo, error) {
	if !r.available() || !staffID.Valid() || currentTokenHash == ([32]byte{}) ||
		idleTimeout <= 0 || idleTimeout > 24*time.Hour {
		return nil, domain.ErrInvalidInput
	}
	rows, err := r.pool.Query(ctx, `
		SELECT s.id, COALESCE(s.user_agent, ''), COALESCE(host(s.ip_address), ''),
		       s.created_at, s.last_seen_at, s.expires_at,
		       (s.token_hash = $2) AS is_current
		FROM staff_sessions s
		WHERE s.staff_id = $1
		  AND EXISTS (
		    SELECT 1 FROM staff_sessions current_session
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
	`, int64(staffID), currentTokenHash[:], idleTimeout.Seconds())
	if err != nil {
		return nil, mapIdentityDBError(err)
	}
	defer rows.Close()
	sessions := make([]domain.StaffSessionInfo, 0)
	for rows.Next() {
		var session domain.StaffSessionInfo
		if err := rows.Scan(&session.ID, &session.UserAgent, &session.IPAddress,
			&session.CreatedAt, &session.LastSeenAt, &session.ExpiresAt, &session.IsCurrent); err != nil {
			return nil, mapIdentityDBError(err)
		}
		sessions = append(sessions, session)
	}
	if err := rows.Err(); err != nil {
		return nil, mapIdentityDBError(err)
	}
	return sessions, nil
}

func (r *StaffAuth) RevokeSessionByID(
	ctx context.Context,
	staffID domain.StaffID,
	sessionID int64,
	currentTokenHash [32]byte,
) (bool, error) {
	if !r.available() || !staffID.Valid() || sessionID <= 0 || currentTokenHash == ([32]byte{}) {
		return false, domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var currentSessionID int64
	err = tx.QueryRow(ctx, `
		SELECT id FROM staff_sessions
		WHERE staff_id = $1 AND token_hash = $2
		  AND revoked_at IS NULL AND expires_at > now() AND mfa_verified_at IS NOT NULL
		FOR UPDATE
	`, int64(staffID), currentTokenHash[:]).Scan(&currentSessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, domain.ErrNotFound
	}
	if err != nil {
		return false, mapIdentityDBError(err)
	}
	var wasCurrent bool
	err = tx.QueryRow(ctx, `
		UPDATE staff_sessions SET revoked_at = now()
		WHERE id = $1 AND staff_id = $2 AND revoked_at IS NULL AND expires_at > now()
		RETURNING token_hash = $3
	`, sessionID, int64(staffID), currentTokenHash[:]).Scan(&wasCurrent)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, domain.ErrNotFound
	}
	if err != nil {
		return false, mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.session.revoke', 'staff_session', $2,
		        jsonb_build_object('was_current', $3::boolean))
	`, int64(staffID), sessionID, wasCurrent); err != nil {
		return false, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, mapIdentityDBError(err)
	}
	return wasCurrent, nil
}

func (r *StaffAuth) RevokeOtherSessions(ctx context.Context, staffID domain.StaffID, currentTokenHash [32]byte) (int64, error) {
	if !r.available() || !staffID.Valid() || currentTokenHash == ([32]byte{}) {
		return 0, domain.ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var currentSessionID int64
	err = tx.QueryRow(ctx, `
		SELECT id FROM staff_sessions
		WHERE staff_id = $1 AND token_hash = $2
		  AND revoked_at IS NULL AND expires_at > now() AND mfa_verified_at IS NOT NULL
		FOR UPDATE
	`, int64(staffID), currentTokenHash[:]).Scan(&currentSessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_sessions SET revoked_at = now()
		WHERE staff_id = $1 AND token_hash <> $2 AND revoked_at IS NULL AND expires_at > now()
	`, int64(staffID), currentTokenHash[:])
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	count := tag.RowsAffected()
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'staff.sessions.revoke_others', 'staff_account', $1,
		        jsonb_build_object('sessions_revoked', $2::bigint))
	`, int64(staffID), count); err != nil {
		return 0, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapIdentityDBError(err)
	}
	return count, nil
}
