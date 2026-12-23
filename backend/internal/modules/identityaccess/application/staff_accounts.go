package application

import (
	"context"
	"net/mail"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

type StaffAccountService struct {
	accounts  ports.StaffAccountRepository
	passwords ports.PasswordHasher
	tokens    ports.OpaqueTokenManager
}

func NewStaffAccountService(
	accounts ports.StaffAccountRepository,
	passwords ports.PasswordHasher,
	tokens ports.OpaqueTokenManager,
) *StaffAccountService {
	return &StaffAccountService{accounts: accounts, passwords: passwords, tokens: tokens}
}

func (s *StaffAccountService) ListStaffAccounts(
	ctx context.Context,
	actorID domain.StaffID,
) ([]domain.StaffAccount, error) {
	if s == nil || s.accounts == nil {
		return nil, domain.ErrInvalidState
	}
	if !actorID.Valid() {
		return nil, domain.ErrInvalidInput
	}
	return s.accounts.ListStaffAccounts(ctx, actorID)
}

func (s *StaffAccountService) CreateStaffAccount(
	ctx context.Context,
	actorID domain.StaffID,
	displayName, email string,
	role domain.StaffRole,
) (domain.StaffAccount, string, error) {
	if s == nil || s.accounts == nil || s.passwords == nil || s.tokens == nil {
		return domain.StaffAccount{}, "", domain.ErrInvalidState
	}
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	if !actorID.Valid() || displayName == "" || len(displayName) > 200 ||
		!validStaffEmail(email) || !role.Valid() {
		return domain.StaffAccount{}, "", domain.ErrInvalidInput
	}

	temporaryPassword, _, err := s.tokens.NewToken()
	if err != nil {
		return domain.StaffAccount{}, "", err
	}
	passwordHash, err := s.passwords.HashPassword(temporaryPassword)
	if err != nil {
		return domain.StaffAccount{}, "", err
	}
	account, err := s.accounts.CreateStaffAccount(ctx, actorID, domain.NewStaffAccount{
		DisplayName:  displayName,
		Email:        email,
		PasswordHash: passwordHash,
		InitialRole:  role,
	})
	if err != nil {
		return domain.StaffAccount{}, "", err
	}
	return account, temporaryPassword, nil
}

func (s *StaffAccountService) SetAccountStatus(
	ctx context.Context,
	actorID, targetID domain.StaffID,
	status domain.AccountStatus,
) error {
	if s == nil || s.accounts == nil {
		return domain.ErrInvalidState
	}
	if !actorID.Valid() || !targetID.Valid() || actorID == targetID ||
		(status != domain.AccountStatusActive && status != domain.AccountStatusInactive) {
		return domain.ErrInvalidInput
	}
	return s.accounts.SetStaffAccountStatus(ctx, actorID, targetID, status)
}

func (s *StaffAccountService) ResetPassword(
	ctx context.Context,
	actorID, targetID domain.StaffID,
) (string, error) {
	if s == nil || s.accounts == nil || s.passwords == nil || s.tokens == nil {
		return "", domain.ErrInvalidState
	}
	if !actorID.Valid() || !targetID.Valid() || actorID == targetID {
		return "", domain.ErrInvalidInput
	}
	temporaryPassword, _, err := s.tokens.NewToken()
	if err != nil {
		return "", err
	}
	passwordHash, err := s.passwords.HashPassword(temporaryPassword)
	if err != nil {
		return "", err
	}
	if err := s.accounts.ResetStaffPassword(ctx, actorID, targetID, passwordHash); err != nil {
		return "", err
	}
	return temporaryPassword, nil
}

func validStaffEmail(value string) bool {
	if value == "" || len(value) > 254 || strings.ContainsAny(value, "\r\n") {
		return false
	}
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value
}
