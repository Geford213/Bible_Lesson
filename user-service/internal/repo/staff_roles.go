package repository

import (
	"context"
	"fmt"
)

// AssignStaffRole and RevokeStaffRole intentionally do not mutate a User-owned
// table. Authorization roles are Auth-owned; callers must use the Auth internal
// role-management contract and then refresh the local read projection.
func (r *StaffManagementRepository) AssignStaffRole(ctx context.Context, actorID, targetID int64, roleCode string) error {
	if r == nil || r.pool == nil || actorID <= 0 || targetID <= 0 ||
		(roleCode != "administrator" && roleCode != "curator") {
		return ErrInvalidInput
	}
	return fmt.Errorf("%w: staff role grants are Auth-owned; use Auth internal API", ErrInvalidState)
}

func (r *StaffManagementRepository) RevokeStaffRole(ctx context.Context, actorID, targetID int64, roleCode string) error {
	if r == nil || r.pool == nil || actorID <= 0 || targetID <= 0 ||
		(roleCode != "administrator" && roleCode != "curator") {
		return ErrInvalidInput
	}
	return fmt.Errorf("%w: staff role revocations are Auth-owned; use Auth internal API", ErrInvalidState)
}
