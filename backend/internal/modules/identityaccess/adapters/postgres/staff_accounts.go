package postgres

import (
	"context"
	"errors"

	legacydomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	legacyrepository "github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffAccounts adapts the existing transactional PostgreSQL staff-management
// repository. The legacy repository rechecks administrator rights and protects
// last-admin, session invalidation and audit invariants inside each transaction.
type StaffAccounts struct {
	legacy *legacyrepository.StaffManagementRepository
}

func NewStaffAccounts(pool *pgxpool.Pool) *StaffAccounts {
	if pool == nil {
		return &StaffAccounts{}
	}
	return &StaffAccounts{legacy: legacyrepository.NewStaffManagementRepository(pool)}
}

var _ ports.StaffAccountRepository = (*StaffAccounts)(nil)

func (r *StaffAccounts) ListStaffAccounts(ctx context.Context, actorID domain.StaffID) ([]domain.StaffAccount, error) {
	if r == nil || r.legacy == nil {
		return nil, domain.ErrInvalidState
	}
	accounts, err := r.legacy.ListStaffAccounts(ctx, int64(actorID))
	if err != nil {
		return nil, mapStaffRepositoryError(err)
	}
	result := make([]domain.StaffAccount, 0, len(accounts))
	for _, account := range accounts {
		result = append(result, mapStaffAccount(account))
	}
	return result, nil
}

func (r *StaffAccounts) CreateStaffAccount(
	ctx context.Context,
	actorID domain.StaffID,
	params domain.NewStaffAccount,
) (domain.StaffAccount, error) {
	if r == nil || r.legacy == nil {
		return domain.StaffAccount{}, domain.ErrInvalidState
	}
	account, err := r.legacy.CreateStaffAccount(
		ctx,
		int64(actorID),
		params.DisplayName,
		params.Email,
		params.PasswordHash,
		string(params.InitialRole),
	)
	if err != nil {
		return domain.StaffAccount{}, mapStaffRepositoryError(err)
	}
	return mapStaffAccount(account), nil
}

func (r *StaffAccounts) SetStaffAccountStatus(
	ctx context.Context,
	actorID, targetID domain.StaffID,
	status domain.AccountStatus,
) error {
	if r == nil || r.legacy == nil {
		return domain.ErrInvalidState
	}
	if err := r.legacy.SetStaffAccountStatus(ctx, int64(actorID), int64(targetID), string(status)); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAccounts) ResetStaffPassword(
	ctx context.Context,
	actorID, targetID domain.StaffID,
	passwordHash string,
) error {
	if r == nil || r.legacy == nil {
		return domain.ErrInvalidState
	}
	if err := r.legacy.ResetStaffPassword(ctx, int64(actorID), int64(targetID), passwordHash); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAccounts) ResetStaffMFA(ctx context.Context, command domain.StaffMFAReset) error {
	if r == nil || r.legacy == nil {
		return domain.ErrInvalidState
	}
	err := r.legacy.ResetStaffMFA(
		ctx,
		int64(command.ActorID),
		int64(command.TargetID),
		command.ActorSessionTokenHash,
		command.ExpectedActorAuthVersion,
		command.ConfirmationEmail,
		command.Reason,
	)
	if err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func mapStaffAccount(account legacydomain.StaffAccountSummary) domain.StaffAccount {
	roles := make([]domain.StaffRole, 0, len(account.Roles))
	for _, role := range account.Roles {
		roles = append(roles, domain.StaffRole(role))
	}
	return domain.StaffAccount{
		ID:                        domain.StaffID(account.ID),
		DisplayName:               account.DisplayName,
		Email:                     account.Email,
		Status:                    domain.AccountStatus(account.AccountStatus),
		Roles:                     roles,
		MustChangePassword:        account.MustChangePassword,
		MFAEnabled:                account.MFAEnabled,
		MFALastResetAt:            account.MFALastResetAt,
		MFALastResetByDisplayName: account.MFALastResetByDisplayName,
		CreatedAt:                 account.CreatedAt,
	}
}

func mapStaffRepositoryError(err error) error {
	switch {
	case errors.Is(err, legacydomain.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, legacydomain.ErrConflict):
		return domain.ErrConflict
	case errors.Is(err, legacydomain.ErrInvalidInput):
		return domain.ErrInvalidInput
	case errors.Is(err, legacydomain.ErrInvalidState):
		return domain.ErrInvalidState
	case errors.Is(err, legacydomain.ErrRateLimited):
		return domain.ErrRateLimited
	default:
		return err
	}
}

type StaffCredentials struct {
	legacy *legacyrepository.StaffAuthRepository
}

func NewStaffCredentials(pool *pgxpool.Pool) *StaffCredentials {
	if pool == nil {
		return &StaffCredentials{}
	}
	return &StaffCredentials{legacy: legacyrepository.NewStaffAuthRepository(pool)}
}

var _ ports.StaffCredentialRepository = (*StaffCredentials)(nil)

func (r *StaffCredentials) GetCredentialsByEmail(ctx context.Context, email string) (domain.StaffCredentials, error) {
	if r == nil || r.legacy == nil {
		return domain.StaffCredentials{}, domain.ErrInvalidState
	}
	credentials, err := r.legacy.GetCredentialsByEmail(ctx, email)
	if err != nil {
		return domain.StaffCredentials{}, mapStaffRepositoryError(err)
	}
	return mapStaffCredentials(credentials), nil
}

func (r *StaffCredentials) GetCredentialsByID(ctx context.Context, staffID domain.StaffID) (domain.StaffCredentials, error) {
	if r == nil || r.legacy == nil {
		return domain.StaffCredentials{}, domain.ErrInvalidState
	}
	credentials, err := r.legacy.GetCredentialsByID(ctx, int64(staffID))
	if err != nil {
		return domain.StaffCredentials{}, mapStaffRepositoryError(err)
	}
	return mapStaffCredentials(credentials), nil
}

func (r *StaffCredentials) UpdatePasswordAndRevokeSessions(
	ctx context.Context,
	staffID domain.StaffID,
	passwordHash string,
) error {
	if r == nil || r.legacy == nil {
		return domain.ErrInvalidState
	}
	if err := r.legacy.UpdatePasswordAndRevokeSessions(ctx, int64(staffID), passwordHash); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func mapStaffCredentials(credentials legacydomain.StaffCredentials) domain.StaffCredentials {
	roles := make([]domain.StaffRole, 0, len(credentials.Roles))
	for _, role := range credentials.Roles {
		roles = append(roles, domain.StaffRole(role))
	}
	return domain.StaffCredentials{
		ID:                 domain.StaffID(credentials.ID),
		AuthVersion:        credentials.AuthVersion,
		DisplayName:        credentials.DisplayName,
		Email:              credentials.Email,
		PasswordHash:       credentials.PasswordHash,
		Status:             domain.AccountStatus(credentials.AccountStatus),
		MustChangePassword: credentials.MustChangePassword,
		MFAEnabled:         credentials.MFAEnabled,
		Roles:              roles,
	}
}
