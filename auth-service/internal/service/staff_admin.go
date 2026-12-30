package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/mail"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type StaffAccountProvision struct {
	StaffID int64
	TemporaryPassword string
}

type staffAccountProvisionStore interface {
	ProvisionStaffAccount(context.Context, string, string, string) (int64, error)
}

type staffBootstrapStore interface {
	BootstrapAdministrator(context.Context, string, string) (domain.StaffAuthorizationSnapshot, bool, error)
}

type StaffAdministratorBootstrap struct {
	Initialized bool
	Created     bool
	Snapshot    domain.StaffAuthorizationSnapshot
}


type staffPasswordResetStore interface {
	ResetStaffPassword(context.Context, int64, int64, string) error
}

type staffAccountStatusStore interface {
	SetStaffAccountStatus(context.Context, int64, int64, string) error
}

type staffAdminMFAResetStore interface {
	ResetStaffMFAByAdmin(context.Context, int64, int64, [32]byte, int64, string, string) error
}

func temporaryStaffPassword() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate temporary staff password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// ProvisionStaffAccount is the Auth-owned portion of staff onboarding. The new
// row is inactive until User Service atomically assigns its first business role.
func (s *StaffAuthService) ProvisionStaffAccount(ctx context.Context, displayName, email string) (StaffAccountProvision, error) {
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	address, parseErr := mail.ParseAddress(email)
	if s == nil || s.store == nil || displayName == "" || len(displayName) > 200 ||
		parseErr != nil || address.Address != email || len(email) > 254 {
		return StaffAccountProvision{}, domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAccountProvisionStore)
	if !ok {
		return StaffAccountProvision{}, domain.ErrInvalidState
	}
	temporary, err := temporaryStaffPassword()
	if err != nil {
		return StaffAccountProvision{}, err
	}
	passwordHash, err := auth.HashPassword(temporary)
	if err != nil {
		return StaffAccountProvision{}, fmt.Errorf("hash initial staff password: %w", err)
	}
	staffID, err := store.ProvisionStaffAccount(ctx, displayName, email, passwordHash)
	if err != nil {
		return StaffAccountProvision{}, err
	}
	return StaffAccountProvision{StaffID: staffID, TemporaryPassword: temporary}, nil
}

// ResetStaffPassword issues a one-time credential and invalidates every session.
func (s *StaffAuthService) ResetStaffPassword(ctx context.Context, actorID, targetID int64) (string, error) {
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 || actorID == targetID {
		return "", domain.ErrInvalidInput
	}
	store, ok := s.store.(staffPasswordResetStore)
	if !ok {
		return "", domain.ErrInvalidState
	}
	temporary, err := temporaryStaffPassword()
	if err != nil {
		return "", err
	}
	passwordHash, err := auth.HashPassword(temporary)
	if err != nil {
		return "", fmt.Errorf("hash replacement staff password: %w", err)
	}
	if err := store.ResetStaffPassword(ctx, actorID, targetID, passwordHash); err != nil {
		return "", err
	}
	return temporary, nil
}

func (s *StaffAuthService) SetStaffAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 || actorID == targetID ||
		(status != "active" && status != "inactive") {
		return domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAccountStatusStore)
	if !ok {
		return domain.ErrInvalidState
	}
	return store.SetStaffAccountStatus(ctx, actorID, targetID, status)
}

// ResetStaffMFAByAdmin verifies the caller's current password and fresh TOTP in
// Auth Service, then executes the audited target reset in the same Auth context.
func (s *StaffAuthService) ResetStaffMFAByAdmin(
	ctx context.Context,
	actorID, targetID int64,
	sessionToken, currentPassword, currentTOTP, confirmationEmail, reason string,
) error {
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 || actorID == targetID || sessionToken == "" {
		return domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAdminMFAResetStore)
	if !ok {
		return domain.ErrInvalidState
	}
	sessionHash := auth.HashToken(sessionToken)
	authVersion, err := s.ReauthenticateForAdminMFASensitiveAction(ctx, actorID, sessionHash, currentPassword, currentTOTP)
	if err != nil {
		return err
	}
	return store.ResetStaffMFAByAdmin(ctx, actorID, targetID, sessionHash, authVersion, confirmationEmail, reason)
}


// BootstrapAdministrator provisions the first administrator from deployment
// configuration. Existing accounts are never promoted and their passwords are
// never replaced; the repository only returns an existing matching admin.
func (s *StaffAuthService) BootstrapAdministrator(
	ctx context.Context,
	email string,
	password string,
) (StaffAdministratorBootstrap, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	address, parseErr := mail.ParseAddress(email)
	if s == nil || s.store == nil || parseErr != nil || address.Address != email || len(email) > 254 {
		return StaffAdministratorBootstrap{}, domain.ErrInvalidInput
	}

	store, ok := s.store.(staffBootstrapStore)
	if !ok {
		return StaffAdministratorBootstrap{}, domain.ErrInvalidState
	}
	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return StaffAdministratorBootstrap{}, domain.ErrInvalidInput
	}
	snapshot, created, err := store.BootstrapAdministrator(ctx, email, passwordHash)
	if err != nil {
		return StaffAdministratorBootstrap{}, err
	}
	if snapshot.StaffID == 0 {
		return StaffAdministratorBootstrap{Initialized: false}, nil
	}
	if snapshot.AccountStatus != "active" || snapshot.AuthorizationRevision <= 0 ||
		!containsBootstrapRole(snapshot.Roles, "administrator") {
		return StaffAdministratorBootstrap{}, domain.ErrInvalidState
	}
	return StaffAdministratorBootstrap{
		Initialized: true,
		Created:     created,
		Snapshot:    snapshot,
	}, nil
}

func containsBootstrapRole(roles []string, want string) bool {
	for _, role := range roles {
		if role == want {
			return true
		}
	}
	return false
}
