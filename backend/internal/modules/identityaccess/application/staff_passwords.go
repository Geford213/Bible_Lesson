package application

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

// StaffPasswordService verifies an existing password and atomically delegates
// replacement/session invalidation to the credential persistence port.
type StaffPasswordService struct {
	credentials ports.StaffCredentialRepository
	passwords   ports.PasswordHasher
}

func NewStaffPasswordService(
	credentials ports.StaffCredentialRepository,
	passwords ports.PasswordHasher,
) *StaffPasswordService {
	return &StaffPasswordService{credentials: credentials, passwords: passwords}
}

func (s *StaffPasswordService) ChangePassword(
	ctx context.Context,
	staffID domain.StaffID,
	currentPassword, newPassword string,
) error {
	if s == nil || s.credentials == nil || s.passwords == nil {
		return domain.ErrInvalidState
	}
	if !staffID.Valid() || currentPassword == "" || len(currentPassword) > 1024 ||
		len(newPassword) < 8 || len(newPassword) > 1024 || currentPassword == newPassword {
		return domain.ErrInvalidInput
	}

	credentials, err := s.credentials.GetCredentialsByID(ctx, staffID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.ErrInvalidCredentials
	}
	if err != nil {
		return err
	}
	if credentials.ID != staffID || credentials.Status != domain.AccountStatusActive || credentials.PasswordHash == "" {
		return domain.ErrInvalidCredentials
	}

	valid, err := s.passwords.VerifyPassword(currentPassword, credentials.PasswordHash)
	if err != nil || !valid {
		return domain.ErrInvalidCredentials
	}
	passwordHash, err := s.passwords.HashPassword(newPassword)
	if err != nil {
		return err
	}
	return s.credentials.UpdatePasswordAndRevokeSessions(ctx, staffID, passwordHash)
}
