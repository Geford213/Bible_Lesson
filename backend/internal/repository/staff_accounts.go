package repository

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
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
