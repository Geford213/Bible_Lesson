package repository

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffManagementRepository выполняет операции управления сотрудниками и назначениями в PostgreSQL.
type StaffManagementRepository struct {
	pool            *pgxpool.Pool
	referralHMACKey []byte
}

var _ interface {
	ListStudentsForStaff(context.Context, int64) ([]domain.AdminStudent, error)
	AssignStudentCurator(context.Context, int64, int64, int64) error
	EndStudentCuratorAssignment(context.Context, int64, int64) error
	SetStudentLabel(context.Context, int64, int64, string) error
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
