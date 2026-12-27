package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

var ErrInvalidMFAReauthentication = errors.New("invalid staff MFA reauthentication")

const staffMFADeviceRotationTTL = 10 * time.Minute

type StaffMFADeviceRotationStart struct {
	RotationID int64
	TOTPSecret string
	TOTPUri    string
	ExpiresAt  time.Time
}

type staffMFASelfManagementStore interface {
	GetStaffMFAStatus(context.Context, int64) (domain.StaffMFAStatus, error)
	StartStaffMFADeviceRotation(context.Context, int64, [32]byte, int64, []byte, time.Time) (int64, error)
	GetStaffMFADeviceRotation(context.Context, int64, int64) (domain.StaffMFADeviceRotation, error)
	CompleteStaffMFADeviceRotation(context.Context, int64, int64, [32]byte, int64, [][32]byte) error
	CancelStaffMFADeviceRotation(context.Context, int64, int64, [32]byte) error
	RotateStaffMFARecoveryCodes(context.Context, int64, int64, [32]byte, [][32]byte) error
}

func (s *StaffAuthService) GetStaffMFAStatus(ctx context.Context, staffID int64) (domain.StaffMFAStatus, error) {
	if staffID <= 0 {
		return domain.StaffMFAStatus{}, domain.ErrInvalidInput
	}
	store, ok := s.store.(staffMFASelfManagementStore)
	if !ok {
		return domain.StaffMFAStatus{}, domain.ErrInvalidState
	}
	return store.GetStaffMFAStatus(ctx, staffID)
}

// StartStaffMFADeviceRotation reauthenticates with the current password and
// current TOTP, consumes that TOTP counter, and stores only an encrypted pending
// secret. The existing active TOTP remains untouched until completion.
func (s *StaffAuthService) StartStaffMFADeviceRotation(
	ctx context.Context,
	staffID int64,
	sessionTokenHash [32]byte,
	currentPassword, currentTOTP string,
) (StaffMFADeviceRotationStart, error) {
	store, ok := s.store.(staffMFASelfManagementStore)
	if !ok || len(s.mfaEncryptionKey) != 32 {
		return StaffMFADeviceRotationStart{}, errInvalidMFAStore
	}
	if sessionTokenHash == ([32]byte{}) {
		return StaffMFADeviceRotationStart{}, domain.ErrInvalidInput
	}
	counter, err := s.verifyCurrentMFAReauthentication(ctx, staffID, currentPassword, currentTOTP)
	if err != nil {
		return StaffMFADeviceRotationStart{}, err
	}
	credentialsStore, ok := s.store.(staffPasswordStore)
	if !ok {
		return StaffMFADeviceRotationStart{}, errInvalidMFAStore
	}
	credentials, err := credentialsStore.GetCredentialsByID(ctx, staffID)
	if err != nil || credentials.ID != staffID || credentials.AccountStatus != "active" {
		return StaffMFADeviceRotationStart{}, ErrInvalidMFAReauthentication
	}
	secret, err := newStaffTOTPSecret()
	if err != nil {
		return StaffMFADeviceRotationStart{}, err
	}
	ciphertext, err := encryptStaffMFASecret(s.mfaEncryptionKey, secret)
	if err != nil {
		return StaffMFADeviceRotationStart{}, err
	}
	expiresAt := s.now().Add(staffMFADeviceRotationTTL)
	rotationID, err := store.StartStaffMFADeviceRotation(ctx, staffID, sessionTokenHash, counter, ciphertext, expiresAt)
	if errors.Is(err, domain.ErrNotFound) {
		return StaffMFADeviceRotationStart{}, ErrInvalidMFAReauthentication
	}
	if err != nil {
		return StaffMFADeviceRotationStart{}, err
	}
	return StaffMFADeviceRotationStart{
		RotationID: rotationID, TOTPSecret: secret,
		TOTPUri: staffTOTPUri(credentials.Email, secret), ExpiresAt: expiresAt,
	}, nil
}

func (s *StaffAuthService) CompleteStaffMFADeviceRotation(
	ctx context.Context,
	staffID, rotationID int64,
	sessionTokenHash [32]byte,
	newTOTP string,
) ([]string, error) {
	store, ok := s.store.(staffMFASelfManagementStore)
	if !ok || len(s.mfaEncryptionKey) != 32 {
		return nil, errInvalidMFAStore
	}
	if staffID <= 0 || rotationID <= 0 || sessionTokenHash == ([32]byte{}) {
		return nil, domain.ErrInvalidInput
	}
	newTOTP = strings.TrimSpace(newTOTP)
	if len(newTOTP) != 6 {
		return nil, ErrInvalidMFACode
	}
	rotation, err := store.GetStaffMFADeviceRotation(ctx, staffID, rotationID)
	if err != nil {
		return nil, ErrInvalidMFACode
	}
	if !rotation.ExpiresAt.After(s.now()) {
		return nil, ErrInvalidMFACode
	}
	secret, err := decryptStaffMFASecret(s.mfaEncryptionKey, rotation.PendingSecretCiphertext)
	if err != nil {
		return nil, err
	}
	counter, valid := verifyStaffTOTP(secret, newTOTP, s.now())
	if !valid {
		return nil, ErrInvalidMFACode
	}
	codes, hashes, err := newStaffMFARecoveryCodes()
	if err != nil {
		return nil, err
	}
	if err := store.CompleteStaffMFADeviceRotation(
		ctx, staffID, rotationID, sessionTokenHash, counter, hashes,
	); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
			return nil, ErrInvalidMFACode
		}
		return nil, err
	}
	return codes, nil
}

func (s *StaffAuthService) CancelStaffMFADeviceRotation(
	ctx context.Context,
	staffID, rotationID int64,
	sessionTokenHash [32]byte,
) error {
	store, ok := s.store.(staffMFASelfManagementStore)
	if !ok {
		return domain.ErrInvalidState
	}
	if staffID <= 0 || rotationID <= 0 || sessionTokenHash == ([32]byte{}) {
		return domain.ErrInvalidInput
	}
	return store.CancelStaffMFADeviceRotation(ctx, staffID, rotationID, sessionTokenHash)
}

// RotateStaffMFARecoveryCodes requires both current password and current TOTP.
// The TOTP counter is consumed in the same DB transaction as replacing every
// stored digest, so concurrent requests using one code cannot both succeed.
func (s *StaffAuthService) RotateStaffMFARecoveryCodes(
	ctx context.Context,
	staffID int64,
	sessionTokenHash [32]byte,
	currentPassword, currentTOTP string,
) ([]string, error) {
	store, ok := s.store.(staffMFASelfManagementStore)
	if !ok {
		return nil, domain.ErrInvalidState
	}
	if sessionTokenHash == ([32]byte{}) {
		return nil, domain.ErrInvalidInput
	}
	counter, err := s.verifyCurrentMFAReauthentication(ctx, staffID, currentPassword, currentTOTP)
	if err != nil {
		return nil, err
	}
	codes, hashes, err := newStaffMFARecoveryCodes()
	if err != nil {
		return nil, err
	}
	if err := store.RotateStaffMFARecoveryCodes(ctx, staffID, counter, sessionTokenHash, hashes); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
			return nil, ErrInvalidMFAReauthentication
		}
		return nil, err
	}
	return codes, nil
}

func (s *StaffAuthService) verifyCurrentMFAReauthentication(
	ctx context.Context,
	staffID int64,
	currentPassword, currentTOTP string,
) (int64, error) {
	counter, _, err := s.verifyCurrentMFAReauthenticationWithVersion(ctx, staffID, currentPassword, currentTOTP)
	return counter, err
}

func (s *StaffAuthService) verifyCurrentMFAReauthenticationWithVersion(
	ctx context.Context,
	staffID int64,
	currentPassword, currentTOTP string,
) (int64, int64, error) {
	if staffID <= 0 || currentPassword == "" || len(currentPassword) > 1024 || len(strings.TrimSpace(currentTOTP)) != 6 {
		return 0, 0, ErrInvalidMFAReauthentication
	}
	credentialsStore, ok := s.store.(staffPasswordStore)
	if !ok {
		return 0, 0, errInvalidMFAStore
	}
	credentials, err := credentialsStore.GetCredentialsByID(ctx, staffID)
	if err != nil || credentials.ID != staffID || credentials.AccountStatus != "active" ||
		!credentials.MFAEnabled || credentials.PasswordHash == "" || credentials.AuthVersion <= 0 {
		return 0, 0, ErrInvalidMFAReauthentication
	}
	validPassword, err := auth.VerifyPassword(currentPassword, credentials.PasswordHash)
	if err != nil || !validPassword {
		return 0, 0, ErrInvalidMFAReauthentication
	}
	mfaStore, ok := s.store.(staffMFAStore)
	if !ok {
		return 0, 0, errInvalidMFAStore
	}
	ciphertext, err := mfaStore.GetMFASecretCiphertext(ctx, staffID)
	if err != nil {
		return 0, 0, ErrInvalidMFAReauthentication
	}
	secret, err := decryptStaffMFASecret(s.mfaEncryptionKey, ciphertext)
	if err != nil {
		return 0, 0, ErrInvalidMFAReauthentication
	}
	counter, valid := verifyStaffTOTP(secret, strings.TrimSpace(currentTOTP), s.now())
	if !valid {
		return 0, 0, ErrInvalidMFAReauthentication
	}
	return counter, credentials.AuthVersion, nil
}

// ReauthenticateForAdminMFASensitiveAction verifies the administrator's current
// password and TOTP, then records the one-time TOTP counter and a fresh DB-backed
// mfa_verified_at on the exact active MFA session. It returns the credential
// version that the final management transaction must still observe.
func (s *StaffAuthService) ReauthenticateForAdminMFASensitiveAction(
	ctx context.Context,
	staffID int64,
	sessionTokenHash [32]byte,
	currentPassword, currentTOTP string,
) (int64, error) {
	if staffID <= 0 || sessionTokenHash == ([32]byte{}) {
		return 0, ErrInvalidMFAReauthentication
	}
	counter, authVersion, err := s.verifyCurrentMFAReauthenticationWithVersion(
		ctx, staffID, currentPassword, currentTOTP,
	)
	if err != nil {
		return 0, err
	}
	store, ok := s.store.(interface {
		RecordStaffMFAReauthentication(context.Context, int64, [32]byte, int64, int64) error
	})
	if !ok {
		return 0, errInvalidMFAStore
	}
	if err := store.RecordStaffMFAReauthentication(ctx, staffID, sessionTokenHash, authVersion, counter); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
			return 0, ErrInvalidMFAReauthentication
		}
		return 0, err
	}
	return authVersion, nil
}
