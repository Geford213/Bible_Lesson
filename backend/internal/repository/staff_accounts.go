package repository

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffManagementRepository выполняет операции управления сотрудниками и назначениями в PostgreSQL.
type StaffManagementRepository struct {
	pool            *pgxpool.Pool
	studentPool     *scopedPool
	systemRunner    *platformpostgres.TransactionRunner
	studentRunner   *platformpostgres.TransactionRunner
	referralHMACKey []byte
}

var _ interface {
	ListStudentsForStaff(context.Context, int64) ([]domain.AdminStudent, error)
	AssignStudentCurator(context.Context, int64, int64, int64) error
	EndStudentCuratorAssignment(context.Context, int64, int64) error
	SetStudentLabel(context.Context, int64, int64, string) error
	EnsureStudentAssigned(context.Context, int64) error
} = (*StaffManagementRepository)(nil)

// NewStaffManagementRepository keeps the one-pool constructor useful for
// repository tests. Production wiring uses the explicit runtime/system split.
func NewStaffManagementRepository(pool *pgxpool.Pool) *StaffManagementRepository {
	runner := platformpostgres.NewTransactionRunner(pool)
	return &StaffManagementRepository{
		pool: pool, studentPool: newScopedPool(pool),
		systemRunner: runner, studentRunner: runner,
	}
}

// NewStaffManagementRepositoryWithPools keeps student-scoped assignment transactions
// on the runtime role while staff-owned reads and trusted load ranking use system.
func NewStaffManagementRepositoryWithPools(runtimePool, systemPool *pgxpool.Pool) *StaffManagementRepository {
	if runtimePool == nil || systemPool == nil {
		return &StaffManagementRepository{}
	}
	return &StaffManagementRepository{
		pool: systemPool, studentPool: newScopedPoolWithPools(runtimePool, systemPool),
		systemRunner:  platformpostgres.NewTransactionRunner(systemPool),
		studentRunner: platformpostgres.NewTransactionRunner(runtimePool),
	}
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
	runner := platformpostgres.NewTransactionRunner(pool)
	return &StaffManagementRepository{
		pool: pool, studentPool: newScopedPool(pool),
		systemRunner: runner, studentRunner: runner,
		referralHMACKey: append([]byte(nil), referralHMACKey...),
	}, nil
}

// NewStaffManagementRepositoryWithPoolsAndReferralHMACKey keeps staff-owned
// queries on the trusted system pool while assignment transactions run through
// the student-scoped runtime pool and consult global load only via bible_system.
func NewStaffManagementRepositoryWithPoolsAndReferralHMACKey(
	runtimePool, systemPool *pgxpool.Pool,
	referralHMACKey []byte,
) (*StaffManagementRepository, error) {
	if runtimePool == nil || systemPool == nil || len(referralHMACKey) != 32 {
		return nil, ErrInvalidInput
	}
	return &StaffManagementRepository{
		pool: systemPool, studentPool: newScopedPoolWithPools(runtimePool, systemPool),
		systemRunner:    platformpostgres.NewTransactionRunner(systemPool),
		studentRunner:   platformpostgres.NewTransactionRunner(runtimePool),
		referralHMACKey: append([]byte(nil), referralHMACKey...),
	}, nil
}
