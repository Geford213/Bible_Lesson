package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// StaffCredentialRepository returns the minimum sensitive projection needed
// for password verification and atomically updates credentials with session
// invalidation.
type StaffCredentialRepository interface {
	GetCredentialsByEmail(context.Context, string) (domain.StaffCredentials, error)
	GetCredentialsByID(context.Context, domain.StaffID) (domain.StaffCredentials, error)
	UpdatePasswordAndRevokeSessions(context.Context, domain.StaffID, string) error
}

// StaffAccountRepository owns staff-account persistence and enforces
// administrative invariants transactionally (including the last active admin).
// Password arguments are hashes, never plaintext credentials.
type StaffAccountRepository interface {
	ListStaffAccounts(context.Context, domain.StaffID) ([]domain.StaffAccount, error)
	CreateStaffAccount(context.Context, domain.StaffID, domain.NewStaffAccount) (domain.StaffAccount, error)
	SetStaffAccountStatus(context.Context, domain.StaffID, domain.StaffID, domain.AccountStatus) error
	ResetStaffPassword(context.Context, domain.StaffID, domain.StaffID, string) error
	ResetStaffMFA(context.Context, domain.StaffMFAReset) error
}

// StaffRoleRepository owns role assignment changes. Implementations must
// preserve the invariant that an active administrator always remains.
type StaffRoleRepository interface {
	AssignStaffRole(context.Context, domain.StaffRoleChange) error
	RevokeStaffRole(context.Context, domain.StaffRoleChange) error
}
