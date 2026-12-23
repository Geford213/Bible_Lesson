package postgres

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	legacyrepository "github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffRoles adapts the existing transactional role repository. Role checks,
// last-active-administrator protection, audit writes and session revocation
// remain in the legacy repository transaction.
type StaffRoles struct {
	legacy *legacyrepository.CatalogRepository
}

func NewStaffRoles(pool *pgxpool.Pool) *StaffRoles {
	if pool == nil {
		return &StaffRoles{}
	}
	return &StaffRoles{legacy: legacyrepository.NewCatalogRepository(pool)}
}

var _ ports.StaffRoleRepository = (*StaffRoles)(nil)

func (r *StaffRoles) AssignStaffRole(ctx context.Context, change domain.StaffRoleChange) error {
	if r == nil || r.legacy == nil {
		return domain.ErrInvalidState
	}
	if err := r.legacy.AssignStaffRole(
		ctx, int64(change.ActorID), int64(change.TargetID), string(change.Role),
	); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffRoles) RevokeStaffRole(ctx context.Context, change domain.StaffRoleChange) error {
	if r == nil || r.legacy == nil {
		return domain.ErrInvalidState
	}
	if err := r.legacy.RevokeStaffRole(
		ctx, int64(change.ActorID), int64(change.TargetID), string(change.Role),
	); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}
