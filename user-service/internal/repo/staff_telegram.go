package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type StaffTelegramRepository struct{ pool DatabaseExecutor }

func NewStaffTelegramRepository(pool DatabaseExecutor) *StaffTelegramRepository {
	return &StaffTelegramRepository{pool: pool}
}

func (r *StaffTelegramRepository) GetBindingStatus(ctx context.Context, staffID int64) (domain.StaffTelegramBindingStatus, error) {
	if staffID <= 0 {
		return domain.StaffTelegramBindingStatus{}, ErrInvalidInput
	}
	var telegramID pgtype.Int8
	var username pgtype.Text
	var active bool
	err := r.pool.QueryRow(ctx, `
		SELECT staff.telegram_id, staff.telegram_username,
		       staff.account_status = 'active' AND EXISTS (
		         SELECT 1 FROM "user".staff_role_assignments assignment
		         JOIN "user".staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = staff.id
		           AND assignment.revoked_at IS NULL AND role.role_code IN ('curator', 'administrator')
		       )
		FROM "user".staff_accounts staff WHERE staff.id = $1
	`, staffID).Scan(&telegramID, &username, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffTelegramBindingStatus{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffTelegramBindingStatus{}, mapDatabaseError("получить состояние Telegram-привязки", err)
	}
	status := domain.StaffTelegramBindingStatus{Linked: telegramID.Valid && active}
	if username.Valid && status.Linked {
		value := username.String
		status.TelegramUsername = &value
	}
	return status, nil
}

// IssueLinkToken хранит только SHA-256 токена; предыдущие неиспользованные коды отзываются.
func (r *StaffTelegramRepository) IssueLinkToken(ctx context.Context, staffID int64, tokenHash [32]byte, expiresAt time.Time) error {
	if staffID <= 0 || expiresAt.IsZero() || !expiresAt.After(time.Now()) {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать создание Telegram-кода привязки", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var activeCurator bool
	err = tx.QueryRow(ctx, `
		SELECT staff.account_status = 'active' AND EXISTS (
			SELECT 1 FROM "user".staff_role_assignments assignment
			JOIN "user".staff_roles role ON role.id = assignment.role_id
			WHERE assignment.staff_id = staff.id
			  AND assignment.revoked_at IS NULL AND role.role_code IN ('curator', 'administrator')
		)
		FROM "user".staff_accounts staff WHERE staff.id = $1 FOR UPDATE
	`, staffID).Scan(&activeCurator)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return mapDatabaseError("проверить сотрудника для Telegram-привязки", err)
	}
	if !activeCurator {
		return ErrInvalidState
	}
	if _, err := tx.Exec(ctx, "DELETE FROM "user".staff_telegram_link_tokens WHERE staff_id = $1 AND consumed_at IS NULL", staffID); err != nil {
		return mapDatabaseError("отозвать предыдущие Telegram-коды привязки", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".staff_telegram_link_tokens (staff_id, token_hash, expires_at)
		VALUES ($1, $2, $3)
	`, staffID, tokenHash[:], expiresAt); err != nil {
		return mapDatabaseError("сохранить Telegram-код привязки", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать Telegram-код привязки", err)
	}
	return nil
}

// BindTelegramAccount подтверждает владение Telegram ID одноразовым кодом из авторизованной веб-сессии.
func (r *StaffTelegramRepository) BindTelegramAccount(ctx context.Context, telegramID int64, username string, tokenHash [32]byte) (domain.StaffTelegramAccount, error) {
	if telegramID <= 0 {
		return domain.StaffTelegramAccount{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("начать подтверждение Telegram-привязки", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var staffID int64
	err = tx.QueryRow(ctx, `
		SELECT staff_id FROM "user".staff_telegram_link_tokens
		WHERE token_hash = $1 AND consumed_at IS NULL AND expires_at > now()
		FOR UPDATE
	`, tokenHash[:]).Scan(&staffID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffTelegramAccount{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("проверить одноразовый Telegram-код", err)
	}
	var account domain.StaffTelegramAccount
	err = tx.QueryRow(ctx, `
		SELECT staff.id, staff.display_name, staff.account_status,
		       EXISTS (
		         SELECT 1 FROM "user".staff_role_assignments assignment
		         JOIN "user".staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = staff.id
		           AND assignment.revoked_at IS NULL AND role.role_code = 'curator'
		       ),
		       EXISTS (
		         SELECT 1 FROM "user".staff_role_assignments assignment
		         JOIN "user".staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = staff.id
		           AND assignment.revoked_at IS NULL AND role.role_code = 'administrator'
		       )
		FROM "user".staff_accounts staff WHERE staff.id = $1 FOR UPDATE
	`, staffID).Scan(&account.StaffID, &account.DisplayName, &account.AccountStatus, &account.IsCurator, &account.IsAdministrator)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffTelegramAccount{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("получить сотрудника для Telegram-привязки", err)
	}
	if account.AccountStatus != "active" || (!account.IsCurator && !account.IsAdministrator) {
		return domain.StaffTelegramAccount{}, ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `
		UPDATE "user".staff_accounts
		SET telegram_id = $2, telegram_username = NULLIF($3, ''), updated_at = now()
		WHERE id = $1
	`, staffID, telegramID, username); err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("сохранить Telegram ID сотрудника", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE "user".staff_telegram_link_tokens SET consumed_at = now() WHERE token_hash = $1", tokenHash[:]); err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("погасить одноразовый Telegram-код", err)
	}
	if err := restoreStaffNotificationsTx(ctx, tx, staffID); err != nil {
		return domain.StaffTelegramAccount{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("зафиксировать Telegram-привязку", err)
	}
	return account, nil
}

func (r *StaffTelegramRepository) FindByTelegramID(ctx context.Context, telegramID int64) (domain.StaffTelegramAccount, error) {
	if telegramID <= 0 {
		return domain.StaffTelegramAccount{}, ErrInvalidInput
	}
	var account domain.StaffTelegramAccount
	err := r.pool.QueryRow(ctx, `
		SELECT staff.id, staff.display_name, staff.account_status,
		       EXISTS (
		         SELECT 1 FROM "user".staff_role_assignments assignment
		         JOIN "user".staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = staff.id
		           AND assignment.revoked_at IS NULL AND role.role_code = 'curator'
		       ),
		       EXISTS (
		         SELECT 1 FROM "user".staff_role_assignments assignment
		         JOIN "user".staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = staff.id
		           AND assignment.revoked_at IS NULL AND role.role_code = 'administrator'
		       )
		FROM "user".staff_accounts staff WHERE staff.telegram_id = $1
	`, telegramID).Scan(&account.StaffID, &account.DisplayName, &account.AccountStatus, &account.IsCurator, &account.IsAdministrator)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffTelegramAccount{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffTelegramAccount{}, mapDatabaseError("найти сотрудника по Telegram ID", err)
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
