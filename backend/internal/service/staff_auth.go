package service

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

var (
	ErrInvalidStaffCredentials = errors.New("invalid staff credentials")
	ErrInvalidStaffSession     = errors.New("invalid staff session")
)

const (
	staffSessionTTL               = 12 * time.Hour
	staffAdministratorIdleTimeout = 15 * time.Minute
	staffDefaultIdleTimeout       = 60 * time.Minute
	staffDummyPassword            = "internal-only-dummy-staff-password-v1"
)

var staffDummyPasswordHashState struct {
	once sync.Once
	hash string
	err  error
}

// loadStaffDummyPasswordHash creates one process-local PBKDF2 hash using the
// same password-hashing implementation and work factor as real staff passwords.
// It is initialized by the authentication service constructor, not per request.
func loadStaffDummyPasswordHash() (string, error) {
	staffDummyPasswordHashState.once.Do(func() {
		staffDummyPasswordHashState.hash, staffDummyPasswordHashState.err = auth.HashPassword(staffDummyPassword)
	})
	return staffDummyPasswordHashState.hash, staffDummyPasswordHashState.err
}

type StaffAuthStore interface {
	GetCredentialsByEmail(context.Context, string) (domain.StaffCredentials, error)
	CreateSession(context.Context, domain.StaffSession) error
	GetActiveSessionByTokenHash(context.Context, [32]byte) (domain.StaffSessionIdentity, error)
	RevokeSessionByTokenHash(context.Context, [32]byte) error
}

type StaffLoginResult struct {
	MFARequired            bool
	MFAEnrollment          bool
	MFAChallengeToken      string
	TOTPSecret             string
	TOTPUri                string
	RecoveryCodes          []string
	StaffID                int64
	DisplayName            string
	Email                  string
	Roles                  []string
	MustChangePassword     bool
	SessionToken           string
	CSRFToken              string
	ExpiresAt              time.Time
	TrustedDeviceToken     string
	TrustedDeviceExpiresAt time.Time
}

type StaffAuthService struct {
	store                StaffAuthStore
	now                  func() time.Time
	mfaEncryptionKey     []byte
	passwordVerifier     func(password, encodedHash string) (bool, error)
	dummyPasswordHash    string
	dummyPasswordHashErr error
}

func NewStaffAuthService(store StaffAuthStore) *StaffAuthService {
	dummyHash, dummyErr := loadStaffDummyPasswordHash()
	return &StaffAuthService{
		store: store, now: time.Now, passwordVerifier: auth.VerifyPassword,
		dummyPasswordHash: dummyHash, dummyPasswordHashErr: dummyErr,
	}
}

// verifyDummyPassword performs the normal PBKDF2 verification cost for login
// identifiers that do not resolve to an active account with a usable hash.
func (s *StaffAuthService) verifyDummyPassword(password string) error {
	if s.dummyPasswordHashErr != nil {
		return s.dummyPasswordHashErr
	}
	if s.passwordVerifier == nil || s.dummyPasswordHash == "" {
		return errors.New("dummy staff password verifier is not initialized")
	}
	_, err := s.passwordVerifier(password, s.dummyPasswordHash)
	return err
}

// Login verifies credentials and starts MFA unless this device has a valid trust cookie.
// The caller must send raw tokens only through appropriately secured cookies,
// must not log them, and must not expose SessionToken in JSON responses.
func (s *StaffAuthService) Login(ctx context.Context, email, password string) (StaffLoginResult, error) {
	return s.login(ctx, email, password, "", "", "")
}

// LoginWithTrustedDevice still requires the account password. A device token
// suppresses the TOTP challenge only while its signature, account version,
// expiry and browser binding remain valid.
func (s *StaffAuthService) LoginWithTrustedDevice(
	ctx context.Context,
	email, password, trustedDeviceToken, userAgent, ipAddress string,
) (StaffLoginResult, error) {
	return s.login(ctx, email, password, trustedDeviceToken, userAgent, ipAddress)
}

func (s *StaffAuthService) login(
	ctx context.Context,
	email, password, trustedDeviceToken, userAgent, ipAddress string,
) (StaffLoginResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || len(email) > 254 || password == "" || len(password) > 1024 {
		return StaffLoginResult{}, ErrInvalidStaffCredentials
	}

	credentials, err := s.store.GetCredentialsByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidInput) {
			if dummyErr := s.verifyDummyPassword(password); dummyErr != nil {
				return StaffLoginResult{}, dummyErr
			}
			return StaffLoginResult{}, ErrInvalidStaffCredentials
		}
		return StaffLoginResult{}, err
	}
	if credentials.AccountStatus != "active" || credentials.PasswordHash == "" {
		if dummyErr := s.verifyDummyPassword(password); dummyErr != nil {
			return StaffLoginResult{}, dummyErr
		}
		return StaffLoginResult{}, ErrInvalidStaffCredentials
	}

	if s.passwordVerifier == nil {
		return StaffLoginResult{}, errors.New("staff password verifier is not initialized")
	}
	valid, err := s.passwordVerifier(password, credentials.PasswordHash)
	if err != nil {
		// A malformed stored hash must not become a fast account-existence oracle.
		if dummyErr := s.verifyDummyPassword(password); dummyErr != nil {
			return StaffLoginResult{}, dummyErr
		}
		return StaffLoginResult{}, ErrInvalidStaffCredentials
	}
	if !valid {
		return StaffLoginResult{}, ErrInvalidStaffCredentials
	}
	if len(s.mfaEncryptionKey) != 32 {
		return StaffLoginResult{}, errInvalidMFAStore
	}

	if credentials.MFAEnabled && s.validTrustedDeviceToken(
		trustedDeviceToken, credentials.ID, credentials.AuthVersion, userAgent,
	) {
		sessionToken, csrfToken, session, err := newStaffMFASession(
			credentials.ID, s.now(), userAgent, ipAddress,
		)
		if err != nil {
			return StaffLoginResult{}, err
		}
		session.AuthVersion = credentials.AuthVersion
		if err := s.store.CreateSession(ctx, session); err != nil {
			return StaffLoginResult{}, err
		}
		return StaffLoginResult{
			StaffID: credentials.ID, DisplayName: credentials.DisplayName, Email: credentials.Email,
			Roles: append([]string(nil), credentials.Roles...), MustChangePassword: credentials.MustChangePassword,
			SessionToken: sessionToken, CSRFToken: csrfToken, ExpiresAt: session.ExpiresAt,
		}, nil
	}

	return s.beginMFAChallenge(ctx, credentials)
}

// Logout revokes a server-side session by the hash of its opaque cookie token.
// Empty or implausibly long tokens are treated as an already-logged-out client.
func (s *StaffAuthService) Logout(ctx context.Context, sessionToken string) error {
	if sessionToken == "" || len(sessionToken) > 128 {
		return nil
	}
	return s.store.RevokeSessionByTokenHash(ctx, auth.HashToken(sessionToken))
}

type staffPasswordStore interface {
	GetCredentialsByID(context.Context, int64) (domain.StaffCredentials, error)
	UpdatePasswordAndRevokeSessions(context.Context, int64, string) error
}

// ChangePassword verifies the current password and atomically invalidates all existing sessions.
func (s *StaffAuthService) ChangePassword(ctx context.Context, staffID int64, currentPassword, newPassword string) error {
	if staffID <= 0 || currentPassword == "" || len(currentPassword) > 1024 ||
		len(newPassword) < 8 || len(newPassword) > 1024 || currentPassword == newPassword {
		return domain.ErrInvalidInput
	}
	store, ok := s.store.(staffPasswordStore)
	if !ok {
		return domain.ErrInvalidState
	}
	credentials, err := store.GetCredentialsByID(ctx, staffID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ErrInvalidStaffSession
		}
		return err
	}
	if credentials.AccountStatus != "active" || credentials.PasswordHash == "" {
		return ErrInvalidStaffSession
	}
	valid, err := auth.VerifyPassword(currentPassword, credentials.PasswordHash)
	if err != nil || !valid {
		return ErrInvalidStaffCredentials
	}
	passwordHash, err := auth.HashPassword(newPassword)
	if err != nil {
		return domain.ErrInvalidInput
	}
	return store.UpdatePasswordAndRevokeSessions(ctx, staffID, passwordHash)
}

// AuthenticateSession validates the opaque session token against the server-side
// session store and returns only the associated non-secret staff identity.
func (s *StaffAuthService) AuthenticateSession(ctx context.Context, sessionToken string) (domain.StaffSessionIdentity, error) {
	if len(sessionToken) != base64.RawURLEncoding.EncodedLen(32) {
		return domain.StaffSessionIdentity{}, ErrInvalidStaffSession
	}
	raw, err := base64.RawURLEncoding.DecodeString(sessionToken)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != sessionToken {
		return domain.StaffSessionIdentity{}, ErrInvalidStaffSession
	}

	identity, err := s.store.GetActiveSessionByTokenHash(ctx, auth.HashToken(sessionToken))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidInput) {
			return domain.StaffSessionIdentity{}, ErrInvalidStaffSession
		}
		return domain.StaffSessionIdentity{}, err
	}
	if identity.StaffID <= 0 || identity.Email == "" || !identity.MFAAuthenticated ||
		identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(s.now()) {
		return domain.StaffSessionIdentity{}, ErrInvalidStaffSession
	}
	if identity.LastSeenAt.IsZero() || s.now().Sub(identity.LastSeenAt) >= staffIdleTimeout(identity) {
		return domain.StaffSessionIdentity{}, ErrInvalidStaffSession
	}
	return identity, nil
}

type staffSessionTouchStore interface {
	TouchSessionByTokenHash(context.Context, [32]byte, time.Duration) error
}

type staffSessionManagementStore interface {
	ListActiveSessions(context.Context, int64, [32]byte, time.Duration) ([]domain.StaffSessionInfo, error)
	RevokeSessionByID(context.Context, int64, int64, [32]byte) (bool, error)
	RevokeOtherSessions(context.Context, int64, [32]byte) (int64, error)
}

func decodeStaffSessionToken(token string) ([32]byte, error) {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return [32]byte{}, ErrInvalidStaffSession
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return [32]byte{}, ErrInvalidStaffSession
	}
	return auth.HashToken(token), nil
}

func (s *StaffAuthService) ListSessions(
	ctx context.Context,
	identity domain.StaffSessionIdentity,
	currentSessionToken string,
) ([]domain.StaffSessionInfo, error) {
	if identity.StaffID <= 0 || !identity.MFAAuthenticated {
		return nil, ErrInvalidStaffSession
	}
	hash, err := decodeStaffSessionToken(currentSessionToken)
	if err != nil {
		return nil, err
	}
	store, ok := s.store.(staffSessionManagementStore)
	if !ok {
		return nil, domain.ErrInvalidState
	}
	return store.ListActiveSessions(ctx, identity.StaffID, hash, staffIdleTimeout(identity))
}

func (s *StaffAuthService) RevokeSession(
	ctx context.Context,
	staffID, sessionID int64,
	currentSessionToken string,
) (bool, error) {
	if staffID <= 0 || sessionID <= 0 {
		return false, domain.ErrInvalidInput
	}
	hash, err := decodeStaffSessionToken(currentSessionToken)
	if err != nil {
		return false, err
	}
	store, ok := s.store.(staffSessionManagementStore)
	if !ok {
		return false, domain.ErrInvalidState
	}
	return store.RevokeSessionByID(ctx, staffID, sessionID, hash)
}

func (s *StaffAuthService) RevokeOtherSessions(
	ctx context.Context,
	staffID int64,
	currentSessionToken string,
) (int64, error) {
	if staffID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	hash, err := decodeStaffSessionToken(currentSessionToken)
	if err != nil {
		return 0, err
	}
	store, ok := s.store.(staffSessionManagementStore)
	if !ok {
		return 0, domain.ErrInvalidState
	}
	return store.RevokeOtherSessions(ctx, staffID, hash)
}

// TouchSession refreshes activity only after HTTP authentication and CSRF checks.
// The store also refuses to revive a session that already exceeded its idle limit.
func (s *StaffAuthService) TouchSession(ctx context.Context, sessionToken string, identity domain.StaffSessionIdentity) error {
	if len(sessionToken) != base64.RawURLEncoding.EncodedLen(32) {
		return ErrInvalidStaffSession
	}
	raw, err := base64.RawURLEncoding.DecodeString(sessionToken)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != sessionToken {
		return ErrInvalidStaffSession
	}
	store, ok := s.store.(staffSessionTouchStore)
	if !ok {
		return domain.ErrInvalidState
	}
	idleTimeout := staffIdleTimeout(identity)
	if identity.StaffID <= 0 || !identity.MFAAuthenticated || identity.LastSeenAt.IsZero() ||
		s.now().Sub(identity.LastSeenAt) >= idleTimeout {
		return ErrInvalidStaffSession
	}
	if err := store.TouchSessionByTokenHash(ctx, auth.HashToken(sessionToken), idleTimeout); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidInput) {
			return ErrInvalidStaffSession
		}
		return err
	}
	return nil
}

func staffIdleTimeout(identity domain.StaffSessionIdentity) time.Duration {
	for _, role := range identity.Roles {
		if role == "administrator" {
			return staffAdministratorIdleTimeout
		}
	}
	return staffDefaultIdleTimeout
}
