package service

import (
	"context"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type staffManagementDirectoryStore interface {
	ListStaffManagementAccounts(context.Context, int64) ([]domain.StaffManagementAccount, error)
}

// ListStaffManagementAccounts returns Auth-owned status, roles, password and MFA
// metadata after the repository independently verifies the current administrator.
func (s *StaffAuthService) ListStaffManagementAccounts(
	ctx context.Context,
	actorID int64,
) ([]domain.StaffManagementAccount, error) {
	if s == nil || s.store == nil || actorID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	store, ok := s.store.(staffManagementDirectoryStore)
	if !ok {
		return nil, domain.ErrInvalidState
	}
	return store.ListStaffManagementAccounts(ctx, actorID)
}
