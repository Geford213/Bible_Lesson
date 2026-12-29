package repository

import (
	"context"
	"errors"
	"time"

	domain "github.com/Quantum103/Tele_arch/user-service/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type StaffTelegramRepository struct{ pool DatabaseExecutor }

func NewStaffTelegramRepository(pool DatabaseExecutor) *StaffTelegramRepository {
	return &StaffTelegramRepository{pool: pool}
}

func (r *StaffTelegramRepository) GetBindingStatus(ctx context.Context, staffID int64) (domain.StaffTelegramBindingStatus, error) {
	if r == nil || r.pool == nil || staffID <= 0 {
		return domain.StaffTelegramBindingStatus{}, ErrInvalidInput
	}

	var telegramID pgtype.Int8
	var username pgtype.Text
	var active bool
	err := r.pool.QueryRow(ctx, `
		SELECT profile.telegram_id,
		       profile.telegram_username,
		       profile.business_status = 'active'
		       AND authorization.auth_status = 'active'
		       AND authorization.role_codes && ARRAY['curator', 'administrator']::text[]
		FROM "user".staff_profiles profile
		LEFT JOIN "user".staff_authorization_projection authorization
		  ON authorization.staff_id = profile.staff_id
		WHERE profile.staff_id = $1
	`, staffID).Scan(&telegramID, &username, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffTelegramBindingStatus{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffTelegramBindingStatus{}, mapDatabaseError("get User staff Telegram binding status", err)
	}

	status := domain.StaffTelegramBindingStatus{Linked: telegramID.Valid && active}
	if username.Valid && status.Linked {
		value := username.String
		status.TelegramUsername = &value
	}
	return status, nil
}

// IssueLinkToken persists only a SHA-256 token digest and revokes older
// outstanding tokens atomically for this User-owned staff profile.
func (r *StaffTelegramRepository) IssueLinkToken(ctx context.Context, staffID int64, tokenHash [32]byte, expiresAt time.Time) error {
	if r == nil || r.pool == nil || staffID <= 0 || expiresAt.IsZero() || !expiresAt.After(time.Now()) {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("begin staff Telegram token issuance", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var eligible bool
	err = tx.QueryRow(ctx, `
		SELECT profile.business_status = 'active'
		       AND authorization.auth_status = 'active'
		       AND authorization.role_codes && ARRAY['curator', 'administrator']::text[]
		FROM "user".staff_profiles profile
		LEFT JOIN "user".staff_authorization_projection authorization
		  ON authorization.staff_id = profile.staff_id
		WHERE profile.staff_id = $1
		FOR UPDATE OF profile
	`, staffID).Scan(&eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("check User staff profile for Telegram token", err)
	}
	if !eligible {
		return ErrInvalidState
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM "user".staff_telegram_link_tokens
		WHERE staff_id = $1 AND consumed_at IS NULL
	`, staffID); err != nil {
		return mapDatabaseError("revoke previous Telegram linking tokens", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".staff_telegram_link_tokens (staff_id, token_hash, expires_at)
		VALUES ($1, $2, $3)
	`, staffID, tokenHash[:], expiresAt); err != nil {
		return mapDatabaseError("persist Telegram linking token digest", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("commit Telegram linking token issuance", err)
	}
	return nil
}

// BindTelegramAccount consumes a single-use token and updates only the User
// business profile. Authentication identity and credentials remain in Auth.
func (r *StaffTelegramRepository) BindTelegramAccount(ctx context.Context, telegramID int64, username string, tokenHash [32]byte) (domain.StaffTelegramAccount, error) {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil || telegramID <= 0 {
		return domain.StaffTelegramAccount{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("begin staff Telegram linking", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var staffID int64
	err = tx.QueryRow(ctx, `
		SELECT staff_id
		FROM "user".staff_telegram_link_tokens
		WHERE token_hash = $1
		  AND consumed_at IS NULL
		  AND expires_at > clock_timestamp()
		FOR UPDATE
	`, tokenHash[:]).Scan(&staffID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffTelegramAccount{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("validate staff Telegram linking token", err)
	}

	var account domain.StaffTelegramAccount
	err = tx.QueryRow(ctx, `
		SELECT profile.staff_id,
		       profile.display_name,
		       CASE
		         WHEN profile.business_status <> 'active' THEN profile.business_status
		         WHEN authorization.auth_status IS DISTINCT FROM 'active' THEN 'inactive'
		         ELSE 'active'
		       END,
		       COALESCE(authorization.role_codes @> ARRAY['curator']::text[], false),
		       COALESCE(authorization.role_codes @> ARRAY['administrator']::text[], false)
		FROM "user".staff_profiles profile
		LEFT JOIN "user".staff_authorization_projection authorization
		  ON authorization.staff_id = profile.staff_id
		WHERE profile.staff_id = $1
		FOR UPDATE OF profile
	`, staffID).Scan(&account.StaffID, &account.DisplayName, &account.AccountStatus, &account.IsCurator, &account.IsAdministrator)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffTelegramAccount{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("load User staff business profile for Telegram linking", err)
	}
	if account.AccountStatus != "active" || (!account.IsCurator && !account.IsAdministrator) {
		return domain.StaffTelegramAccount{}, ErrInvalidState
	}

	if _, err := tx.Exec(ctx, `
		UPDATE "user".staff_profiles
		SET telegram_id = $2,
		    telegram_username = NULLIF($3, ''),
		    updated_at = clock_timestamp()
		WHERE staff_id = $1
	`, staffID, telegramID, username); err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("update User staff Telegram profile", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE "user".staff_telegram_link_tokens
		SET consumed_at = clock_timestamp()
		WHERE token_hash = $1 AND consumed_at IS NULL
	`, tokenHash[:]); err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("consume staff Telegram linking token", err)
	}
	if err := restoreStaffNotificationsTx(ctx, tx, staffID); err != nil {
		return domain.StaffTelegramAccount{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("commit User staff Telegram linking", err)
	}
	return account, nil
}

func (r *StaffTelegramRepository) FindByTelegramID(ctx context.Context, telegramID int64) (domain.StaffTelegramAccount, error) {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil || telegramID <= 0 {
		return domain.StaffTelegramAccount{}, ErrInvalidInput
	}
	var account domain.StaffTelegramAccount
	err := r.pool.QueryRow(ctx, `
		SELECT profile.staff_id,
		       profile.display_name,
		       CASE
		         WHEN profile.business_status <> 'active' THEN profile.business_status
		         WHEN authorization.auth_status IS DISTINCT FROM 'active' THEN 'inactive'
		         ELSE 'active'
		       END,
		       COALESCE(authorization.role_codes @> ARRAY['curator']::text[], false),
		       COALESCE(authorization.role_codes @> ARRAY['administrator']::text[], false)
		FROM "user".staff_profiles profile
		LEFT JOIN "user".staff_authorization_projection authorization
		  ON authorization.staff_id = profile.staff_id
		WHERE profile.telegram_id = $1
	`, telegramID).Scan(&account.StaffID, &account.DisplayName, &account.AccountStatus, &account.IsCurator, &account.IsAdministrator)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffTelegramAccount{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("find User staff profile by Telegram ID", err)
	}
	return account, nil
}

var _ interface {
	GetBindingStatus(context.Context, int64) (domain.StaffTelegramBindingStatus, error)
	IssueLinkToken(context.Context, int64, [32]byte, time.Time) error
	BindTelegramAccount(context.Context, int64, string, [32]byte) (domain.StaffTelegramAccount, error)
	FindByTelegramID(context.Context, int64) (domain.StaffTelegramAccount, error)
	RestoreNotifications(context.Context, int64) error
	ListNotifications(context.Context, int64, int) ([]domain.CuratorNotification, error)
	GetNotificationPreferences(context.Context, int64) (domain.StaffNotificationPreferences, error)
	UpdateNotificationPreferences(context.Context, int64, domain.StaffNotificationPreferences) error
	GetUnreadMessageReminderInterval(context.Context, int64) (int, error)
	SetUnreadMessageReminderInterval(context.Context, int64, int) error
} = (*StaffTelegramRepository)(nil)
