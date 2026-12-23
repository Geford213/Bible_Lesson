package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

func NewStaffAccountFacade(useCases *application.StaffAccountService) StaffAccountAdministration {
	return &staffAccountFacade{useCases: useCases}
}

type staffAccountFacade struct {
	useCases *application.StaffAccountService
}

var _ StaffAccountAdministration = (*staffAccountFacade)(nil)

func (f *staffAccountFacade) ListStaffAccounts(ctx context.Context, actorID int64) ([]StaffAccount, error) {
	if f == nil || f.useCases == nil {
		return nil, domain.ErrInvalidState
	}
	accounts, err := f.useCases.ListStaffAccounts(ctx, domain.StaffID(actorID))
	if err != nil {
		return nil, err
	}
	result := make([]StaffAccount, 0, len(accounts))
	for _, account := range accounts {
		result = append(result, mapStaffAccount(account))
	}
	return result, nil
}

func (f *staffAccountFacade) CreateStaffAccount(
	ctx context.Context,
	command CreateStaffAccountCommand,
) (CreatedStaffAccount, error) {
	if f == nil || f.useCases == nil {
		return CreatedStaffAccount{}, domain.ErrInvalidState
	}
	account, temporaryPassword, err := f.useCases.CreateStaffAccount(
		ctx,
		domain.StaffID(command.ActorID),
		command.DisplayName,
		command.Email,
		domain.StaffRole(command.InitialRole),
	)
	if err != nil {
		return CreatedStaffAccount{}, err
	}
	return CreatedStaffAccount{
		Account:           mapStaffAccount(account),
		TemporaryPassword: temporaryPassword,
	}, nil
}

func (f *staffAccountFacade) SetAccountStatus(
	ctx context.Context,
	actorID, targetID int64,
	status string,
) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.SetAccountStatus(
		ctx,
		domain.StaffID(actorID),
		domain.StaffID(targetID),
		domain.AccountStatus(status),
	)
}

func (f *staffAccountFacade) ResetPassword(ctx context.Context, actorID, targetID int64) (string, error) {
	if f == nil || f.useCases == nil {
		return "", domain.ErrInvalidState
	}
	return f.useCases.ResetPassword(ctx, domain.StaffID(actorID), domain.StaffID(targetID))
}

func mapStaffAccount(account domain.StaffAccount) StaffAccount {
	roles := make([]string, 0, len(account.Roles))
	for _, role := range account.Roles {
		roles = append(roles, string(role))
	}
	return StaffAccount{
		ID:                        int64(account.ID),
		DisplayName:               account.DisplayName,
		Email:                     account.Email,
		AccountStatus:             string(account.Status),
		Roles:                     roles,
		MustChangePassword:        account.MustChangePassword,
		MFAEnabled:                account.MFAEnabled,
		MFALastResetAt:            account.MFALastResetAt,
		MFALastResetByDisplayName: account.MFALastResetByDisplayName,
		CreatedAt:                 account.CreatedAt,
	}
}
