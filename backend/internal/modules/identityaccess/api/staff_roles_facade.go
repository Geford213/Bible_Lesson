package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

func NewStaffRoleFacade(useCases *application.StaffRoleService) StaffRoleAdministration {
	return &staffRoleFacade{useCases: useCases}
}

type staffRoleFacade struct {
	useCases *application.StaffRoleService
}

var _ StaffRoleAdministration = (*staffRoleFacade)(nil)

func (f *staffRoleFacade) AssignStaffRole(
	ctx context.Context,
	actorID, targetID int64,
	role string,
) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.AssignStaffRole(ctx, domain.StaffRoleChange{
		ActorID: domain.StaffID(actorID), TargetID: domain.StaffID(targetID),
		Role: domain.StaffRole(role),
	})
}

func (f *staffRoleFacade) RevokeStaffRole(
	ctx context.Context,
	actorID, targetID int64,
	role string,
) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.RevokeStaffRole(ctx, domain.StaffRoleChange{
		ActorID: domain.StaffID(actorID), TargetID: domain.StaffID(targetID),
		Role: domain.StaffRole(role),
	})
}
