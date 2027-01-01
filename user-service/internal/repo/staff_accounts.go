package repository

import (
	"context"
	"fmt"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type StaffManagementRepository struct {
	pool DatabaseExecutor
	referralHMACKey []byte
}

func NewStaffManagementRepository(pool DatabaseExecutor) *StaffManagementRepository {
	return &StaffManagementRepository{pool: pool}
}

func NewStaffManagementRepositoryWithReferralHMACKey(pool DatabaseExecutor, key []byte) (*StaffManagementRepository, error) {
	if pool == nil {
		return nil, fmt.Errorf("staff management PostgreSQL pool is required")
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("staff referral HMAC key must contain 32 bytes")
	}
	return &StaffManagementRepository{pool: pool, referralHMACKey: append([]byte(nil), key...)}, nil
}

// ListStaffAccounts returns only User-owned profile data. Auth-owned credentials,
// MFA state, account status and roles are merged by StaffManagementService.
func (r *StaffManagementRepository) ListStaffAccounts(ctx context.Context, actorID int64) ([]models.StaffAccountSummary, error) {
	if r == nil || r.pool == nil || actorID <= 0 {
		return nil, ErrInvalidInput
	}
	if err := requireActiveRole(ctx, r.pool, actorID, "administrator"); err != nil {
		return nil, err
	}
	ctx = withSystemAccess(ctx)
	rows, err := r.pool.Query(ctx, `
		SELECT staff_id, display_name
		  FROM "user".staff_profiles
		 ORDER BY created_at DESC, staff_id DESC
	`)
	if err != nil {
		return nil, mapDatabaseError("list staff business profiles", err)
	}
	defer rows.Close()

	result := make([]models.StaffAccountSummary, 0)
	for rows.Next() {
		var account models.StaffAccountSummary
		if err := rows.Scan(&account.ID, &account.DisplayName); err != nil {
			return nil, mapDatabaseError("scan staff business profile", err)
		}
		result = append(result, account)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("iterate staff business profiles", err)
	}
	return result, nil
}
