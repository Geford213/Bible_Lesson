package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

const staffMFADeviceRotationTTL = 10 * time.Minute

type StaffMFADeviceRotationGrant struct {
	RotationID int64
	TOTPSecret string
	TOTPUri    string
	ExpiresAt  time.Time
}

// StaffMFAService owns staff-initiated MFA management. Secret encryption,
// one-time TOTP/recovery consumption and audit writes are delegated through
// explicit ports; no plaintext recovery code is ever persisted.
type StaffMFAService struct {
	credentials ports.StaffCredentialRepository
	mfa         ports.StaffMFARepository
	accounts    ports.StaffAccountRepository
	passwords   ports.PasswordHasher
	tokens      ports.OpaqueTokenManager
	cipher      ports.MFASecretCipher
	clock       ports.Clock
}

func NewStaffMFAService(
	credentials ports.StaffCredentialRepository,
	mfa ports.StaffMFARepository,
	accounts ports.StaffAccountRepository,
	passwords ports.PasswordHasher,
	tokens ports.OpaqueTokenManager,
	cipher ports.MFASecretCipher,
	clock ports.Clock,
) *StaffMFAService {
	return &StaffMFAService{
		credentials: credentials, mfa: mfa, accounts: accounts,
		passwords: passwords, tokens: tokens, cipher: cipher, clock: clock,
	}
}

func (s *StaffMFAService) GetStatus(ctx context.Context, staffID domain.StaffID) (domain.StaffMFAStatus, error) {
	if s == nil || s.mfa == nil {
		return domain.StaffMFAStatus{}, domain.ErrInvalidState
	}
	if !staffID.Valid() {
		return domain.StaffMFAStatus{}, domain.ErrInvalidInput
	}
	return s.mfa.GetStaffMFAStatus(ctx, staffID)
}

// StartDeviceRotation reauthenticates with the current password and current
// TOTP, consumes that counter, and stores only an encrypted pending seed. The
// active authenticator remains valid until the replacement is confirmed.
func (s *StaffMFAService) StartDeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	sessionToken string,
	currentPassword, currentTOTP string,
) (StaffMFADeviceRotationGrant, error) {
	if !s.ready() {
		return StaffMFADeviceRotationGrant{}, domain.ErrInvalidState
	}
	sessionHash, err := sessionTokenHash(sessionToken, s.tokens)
	if err != nil {
		return StaffMFADeviceRotationGrant{}, domain.ErrInvalidSession
	}
	counter, _, credentials, err := s.verifyCurrentMFA(ctx, staffID, currentPassword, currentTOTP)
	if err != nil {
		return StaffMFADeviceRotationGrant{}, err
	}
	secret, err := newStaffTOTPSecret()
	if err != nil {
		return StaffMFADeviceRotationGrant{}, err
	}
	ciphertext, err := s.cipher.EncryptSecret([]byte(secret))
	if err != nil {
		return StaffMFADeviceRotationGrant{}, err
	}
	expiresAt := s.clock.Now().Add(staffMFADeviceRotationTTL)
	rotationID, err := s.mfa.StartStaffMFADeviceRotation(
		ctx, staffID, sessionHash, counter, ciphertext, expiresAt,
	)
	if errors.Is(err, domain.ErrNotFound) {
		return StaffMFADeviceRotationGrant{}, domain.ErrInvalidCredentials
	}
	if err != nil {
		return StaffMFADeviceRotationGrant{}, err
	}
	return StaffMFADeviceRotationGrant{
		RotationID: rotationID, TOTPSecret: secret,
		TOTPUri: staffTOTPUri(credentials.Email, secret), ExpiresAt: expiresAt,
	}, nil
}

func (s *StaffMFAService) CompleteDeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	rotationID int64,
	sessionToken, newTOTP string,
) ([]string, error) {
	if !s.ready() {
		return nil, domain.ErrInvalidState
	}
	sessionHash, err := sessionTokenHash(sessionToken, s.tokens)
	if err != nil {
		return nil, domain.ErrInvalidSession
	}
	if !staffID.Valid() || rotationID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	rotation, err := s.mfa.GetStaffMFADeviceRotation(ctx, staffID, rotationID)
	if err != nil || rotation.StaffID != staffID || !rotation.ExpiresAt.After(s.clock.Now()) {
		return nil, domain.ErrInvalidMFACode
	}
	secretText, err := s.cipher.DecryptSecret(rotation.PendingSecretCiphertext)
	if err != nil {
		return nil, err
	}
	secret, err := decodeStaffTOTPSecret(secretText)
	if err != nil {
		return nil, domain.ErrInvalidMFACode
	}
	counter, valid := verifyStaffTOTP(secret, strings.TrimSpace(newTOTP), s.clock.Now())
	if !valid {
		return nil, domain.ErrInvalidMFACode
	}
	codes, hashes, err := newStaffMFARecoveryCodes()
	if err != nil {
		return nil, err
	}
	err = s.mfa.CompleteStaffMFADeviceRotation(
		ctx, staffID, rotationID, sessionHash, counter, hashes,
	)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
		return nil, domain.ErrInvalidMFACode
	}
	if err != nil {
		return nil, err
	}
	return codes, nil
}

func (s *StaffMFAService) CancelDeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	rotationID int64,
	sessionToken string,
) error {
	if s == nil || s.mfa == nil || s.tokens == nil {
		return domain.ErrInvalidState
	}
	if !staffID.Valid() || rotationID <= 0 {
		return domain.ErrInvalidInput
	}
	sessionHash, err := sessionTokenHash(sessionToken, s.tokens)
	if err != nil {
		return domain.ErrInvalidSession
	}
	return s.mfa.CancelStaffMFADeviceRotation(ctx, staffID, rotationID, sessionHash)
}

// RotateRecoveryCodes requires both current password and TOTP. The repository
// consumes the new TOTP counter and replaces every stored digest atomically.
func (s *StaffMFAService) RotateRecoveryCodes(
	ctx context.Context,
	staffID domain.StaffID,
	sessionToken, currentPassword, currentTOTP string,
) ([]string, error) {
	if !s.ready() {
		return nil, domain.ErrInvalidState
	}
	sessionHash, err := sessionTokenHash(sessionToken, s.tokens)
	if err != nil {
		return nil, domain.ErrInvalidSession
	}
	counter, _, _, err := s.verifyCurrentMFA(ctx, staffID, currentPassword, currentTOTP)
	if err != nil {
		return nil, err
	}
	codes, hashes, err := newStaffMFARecoveryCodes()
	if err != nil {
		return nil, err
	}
	err = s.mfa.RotateStaffMFARecoveryCodes(ctx, staffID, counter, sessionHash, hashes)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
		return nil, domain.ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// ResetStaffMFA first records a fresh, one-time TOTP proof on the actor's exact
// session. The account repository then rechecks administrator role, auth
// version, target confirmation and last-usable-admin protections transactionally.
func (s *StaffMFAService) ResetStaffMFA(
	ctx context.Context,
	actorID, targetID domain.StaffID,
	sessionToken, currentPassword, currentTOTP, confirmationEmail, reason string,
) error {
	if !s.ready() || s.accounts == nil {
		return domain.ErrInvalidState
	}
	if !actorID.Valid() || !targetID.Valid() || actorID == targetID ||
		strings.TrimSpace(confirmationEmail) == "" || strings.TrimSpace(reason) == "" ||
		len(reason) > 1000 {
		return domain.ErrInvalidInput
	}
	sessionHash, err := sessionTokenHash(sessionToken, s.tokens)
	if err != nil {
		return domain.ErrInvalidSession
	}
	counter, authVersion, credentials, err := s.verifyCurrentMFA(ctx, actorID, currentPassword, currentTOTP)
	if err != nil {
		return err
	}
	if !credentialsHasRole(credentials, domain.StaffRoleAdministrator) {
		return domain.ErrInvalidState
	}
	if err := s.mfa.RecordStaffMFAReauthentication(
		ctx, actorID, sessionHash, authVersion, counter,
	); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
			return domain.ErrInvalidCredentials
		}
		return err
	}
	return s.accounts.ResetStaffMFA(ctx, domain.StaffMFAReset{
		ActorID: actorID, TargetID: targetID, ActorSessionTokenHash: sessionHash,
		ExpectedActorAuthVersion: authVersion,
		ConfirmationEmail:        strings.ToLower(strings.TrimSpace(confirmationEmail)),
		Reason:                   strings.TrimSpace(reason),
	})
}

func (s *StaffMFAService) ready() bool {
	return s != nil && s.credentials != nil && s.mfa != nil && s.passwords != nil &&
		s.tokens != nil && s.cipher != nil && s.clock != nil
}

func (s *StaffMFAService) verifyCurrentMFA(
	ctx context.Context,
	staffID domain.StaffID,
	currentPassword, currentTOTP string,
) (int64, int64, domain.StaffCredentials, error) {
	if !staffID.Valid() || currentPassword == "" || len(currentPassword) > 1024 ||
		len(strings.TrimSpace(currentTOTP)) != 6 {
		return 0, 0, domain.StaffCredentials{}, domain.ErrInvalidCredentials
	}
	credentials, err := s.credentials.GetCredentialsByID(ctx, staffID)
	if err != nil || credentials.ID != staffID || credentials.Status != domain.AccountStatusActive ||
		!credentials.MFAEnabled || credentials.PasswordHash == "" || credentials.AuthVersion <= 0 {
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return 0, 0, domain.StaffCredentials{}, err
		}
		return 0, 0, domain.StaffCredentials{}, domain.ErrInvalidCredentials
	}
	validPassword, err := s.passwords.VerifyPassword(currentPassword, credentials.PasswordHash)
	if err != nil || !validPassword {
		return 0, 0, domain.StaffCredentials{}, domain.ErrInvalidCredentials
	}
	ciphertext, err := s.mfa.GetMFASecretCiphertext(ctx, staffID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, 0, domain.StaffCredentials{}, domain.ErrInvalidCredentials
		}
		return 0, 0, domain.StaffCredentials{}, err
	}
	secretText, err := s.cipher.DecryptSecret(ciphertext)
	if err != nil {
		return 0, 0, domain.StaffCredentials{}, domain.ErrInvalidCredentials
	}
	secret, err := decodeStaffTOTPSecret(secretText)
	if err != nil {
		return 0, 0, domain.StaffCredentials{}, domain.ErrInvalidCredentials
	}
	counter, valid := verifyStaffTOTP(secret, currentTOTP, s.clock.Now())
	if !valid {
		return 0, 0, domain.StaffCredentials{}, domain.ErrInvalidCredentials
	}
	return counter, credentials.AuthVersion, credentials, nil
}

func credentialsHasRole(credentials domain.StaffCredentials, role domain.StaffRole) bool {
	for _, assigned := range credentials.Roles {
		if assigned == role {
			return true
		}
	}
	return false
}
