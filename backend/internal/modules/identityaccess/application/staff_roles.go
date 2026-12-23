package application

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

// StaffRoleService validates role-change commands before delegating the
// authoritative authorization and transactional invariants to persistence.
type StaffRoleService struct {
	roles ports.StaffRoleRepository
}

func NewStaffRoleService(roles ports.StaffRoleRepository) *StaffRoleService {
	return &StaffRoleService{roles: roles}
}

func (s *StaffRoleService) AssignStaffRole(ctx context.Context, change domain.StaffRoleChange) error {
	if s == nil || s.roles == nil {
		return domain.ErrInvalidState
	}
	if !change.ActorID.Valid() || !change.TargetID.Valid() ||
		change.ActorID == change.TargetID || !change.Role.Valid() {
		return domain.ErrInvalidInput
	}
	return s.roles.AssignStaffRole(ctx, change)
}

func (s *StaffRoleService) RevokeStaffRole(ctx context.Context, change domain.StaffRoleChange) error {
	if s == nil || s.roles == nil {
		return domain.ErrInvalidState
	}
	if !change.ActorID.Valid() || !change.TargetID.Valid() ||
		change.ActorID == change.TargetID || !change.Role.Valid() {
		return domain.ErrInvalidInput
	}
	return s.roles.RevokeStaffRole(ctx, change)
}
