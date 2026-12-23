package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (r *StaffAuth) available() bool {
	return r != nil && r.pool != nil
}

func mapIdentityDBError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return fmt.Errorf("Identity & Access PostgreSQL conflict: %w", domain.ErrConflict)
		case "23503", "23514", "22P02":
			return fmt.Errorf("Identity & Access PostgreSQL invalid data: %w", domain.ErrInvalidInput)
		case "40001", "40P01":
			return fmt.Errorf("Identity & Access PostgreSQL transaction retry: %w", domain.ErrConflict)
		}
	}
	return err
}

func insertStaffSessionTx(ctx context.Context, tx pgx.Tx, session domain.StaffSession) error {
	if !session.StaffID.Valid() || session.AuthVersion <= 0 ||
		session.ExpiresAt.IsZero() || !session.ExpiresAt.After(time.Now()) ||
		session.TokenHash == ([32]byte{}) || session.CSRFTokenHash == ([32]byte{}) {
		return domain.ErrInvalidInput
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO staff_sessions
			(staff_id, token_hash, csrf_token_hash, expires_at, mfa_verified_at, user_agent, ip_address)
		SELECT id, $2, $3, $4, now(), $5, NULLIF($6, '')::inet
		FROM staff_accounts
		WHERE id = $1 AND account_status = 'active' AND auth_version = $7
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

func requireMFAOwnerSessionTx(ctx context.Context, tx pgx.Tx, staffID domain.StaffID, sessionTokenHash [32]byte) error {
	var sessionID int64
	err := tx.QueryRow(ctx, `
		SELECT id FROM staff_sessions
		WHERE staff_id = $1 AND token_hash = $2
		  AND revoked_at IS NULL AND expires_at > now()
		  AND mfa_verified_at IS NOT NULL
		  AND last_seen_at > now() - INTERVAL '60 minutes'
		FOR UPDATE
	`, int64(staffID), sessionTokenHash[:]).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapIdentityDBError(err)
	}
	return nil
}

const staffMFARecoveryHashCount = 10

func insertStaffMFARecoveryHashesTx(ctx context.Context, tx pgx.Tx, staffID domain.StaffID, hashes [][32]byte) error {
	if len(hashes) != staffMFARecoveryHashCount {
		return domain.ErrInvalidInput
	}
	for _, digest := range hashes {
		if digest == ([32]byte{}) {
			return domain.ErrInvalidInput
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO staff_mfa_recovery_codes (staff_id, code_hash) VALUES ($1, $2)
		`, int64(staffID), digest[:]); err != nil {
			return mapIdentityDBError(err)
		}
	}
	return nil
}

func expireStaffMFADeviceRotationsTx(ctx context.Context, tx pgx.Tx, staffID domain.StaffID) error {
	rows, err := tx.Query(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'expired', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE staff_id = $1 AND status = 'pending' AND expires_at <= now()
		RETURNING id
	`, int64(staffID))
	if err != nil {
		return mapIdentityDBError(err)
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return mapIdentityDBError(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return mapIdentityDBError(err)
	}
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'staff.mfa.device_rotation.expired', 'staff_account', $1,
				jsonb_build_object('rotation_id', $2::bigint))
		`, int64(staffID), id); err != nil {
			return mapIdentityDBError(err)
		}
	}
	return nil
}

func cancelPendingStaffMFADeviceRotationsTx(ctx context.Context, tx pgx.Tx, staffID domain.StaffID) (int64, error) {
	if !staffID.Valid() {
		return 0, domain.ErrInvalidInput
	}
	tag, err := tx.Exec(ctx, `
		UPDATE staff_mfa_device_rotations
		SET status = 'cancelled', pending_secret_ciphertext = NULL, finished_at = now()
		WHERE staff_id = $1 AND status = 'pending'
	`, int64(staffID))
	if err != nil {
		return 0, mapIdentityDBError(err)
	}
	return tag.RowsAffected(), nil
}
