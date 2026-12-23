package application

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

const (
	staffSessionTTL               = 12 * time.Hour
	staffAdministratorIdleTimeout = 15 * time.Minute
	staffDefaultIdleTimeout       = 60 * time.Minute
	staffMFAChallengeTTL          = 5 * time.Minute
	staffMFARecoveryCodeCount     = 10
	staffMFATOTPPeriod            = 30 * time.Second
	staffDummyPassword            = "internal-only-dummy-staff-password-v1"
)

// StaffLoginGrant contains one-time secrets for the inbound adapter. It must
// never be logged or serialized wholesale; session and CSRF tokens belong in
// secure cookies, while recovery codes are shown only once after enrollment.
type StaffLoginGrant struct {
	MFARequired            bool
	MFAEnrollment          bool
	MFAChallengeToken      string
	TOTPSecret             string
	TOTPUri                string
	RecoveryCodes          []string
	Principal              domain.StaffPrincipal
	SessionToken           string
	CSRFToken              string
	ExpiresAt              time.Time
	TrustedDeviceToken     string
	TrustedDeviceExpiresAt time.Time
}

// StaffAuthenticationService coordinates staff credentials, MFA challenges,
// session lifecycle and trusted-device cookies. PostgreSQL owns all security
// state transitions that must be atomic, especially second-factor consumption
// and session creation.
type StaffAuthenticationService struct {
	credentials ports.StaffCredentialRepository
	sessions    ports.StaffSessionRepository
	mfa         ports.StaffMFARepository
	passwords   ports.PasswordHasher
	tokens      ports.OpaqueTokenManager
	cipher      ports.MFASecretCipher
	trusted     ports.TrustedDeviceTokenManager
	clock       ports.Clock
	dummyHash   string
}

func NewStaffAuthenticationService(
	credentials ports.StaffCredentialRepository,
	sessions ports.StaffSessionRepository,
	mfa ports.StaffMFARepository,
	passwords ports.PasswordHasher,
	tokens ports.OpaqueTokenManager,
	cipher ports.MFASecretCipher,
	trusted ports.TrustedDeviceTokenManager,
	clock ports.Clock,
) (*StaffAuthenticationService, error) {
	if credentials == nil || sessions == nil || mfa == nil || passwords == nil ||
		tokens == nil || cipher == nil || trusted == nil || clock == nil {
		return nil, domain.ErrInvalidState
	}
	dummyHash, err := passwords.HashPassword(staffDummyPassword)
	if err != nil || dummyHash == "" {
		if err == nil {
			err = domain.ErrInvalidState
		}
		return nil, fmt.Errorf("initialize dummy staff password hash: %w", err)
	}
	return &StaffAuthenticationService{
		credentials: credentials, sessions: sessions, mfa: mfa,
		passwords: passwords, tokens: tokens, cipher: cipher,
		trusted: trusted, clock: clock, dummyHash: dummyHash,
	}, nil
}

// Login always verifies the password first. A valid trusted-device token only
// suppresses the second factor; it never replaces password authentication.
func (s *StaffAuthenticationService) Login(
	ctx context.Context,
	email, password, trustedDeviceToken, userAgent, ipAddress string,
) (StaffLoginGrant, error) {
	if s == nil || password == "" || len(password) > 1024 {
		return StaffLoginGrant{}, domain.ErrInvalidCredentials
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || len(email) > 254 || strings.ContainsAny(email, "\r\n") {
		_ = s.verifyDummyPassword(password)
		return StaffLoginGrant{}, domain.ErrInvalidCredentials
	}
	credentials, err := s.credentials.GetCredentialsByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidInput) {
			_ = s.verifyDummyPassword(password)
			return StaffLoginGrant{}, domain.ErrInvalidCredentials
		}
		return StaffLoginGrant{}, err
	}
	if credentials.Status != domain.AccountStatusActive || credentials.PasswordHash == "" {
		_ = s.verifyDummyPassword(password)
		return StaffLoginGrant{}, domain.ErrInvalidCredentials
	}
	valid, err := s.passwords.VerifyPassword(password, credentials.PasswordHash)
	if err != nil {
		_ = s.verifyDummyPassword(password)
		return StaffLoginGrant{}, domain.ErrInvalidCredentials
	}
	if !valid {
		return StaffLoginGrant{}, domain.ErrInvalidCredentials
	}
	if !credentials.ID.Valid() || credentials.AuthVersion <= 0 {
		return StaffLoginGrant{}, domain.ErrInvalidCredentials
	}

	if credentials.MFAEnabled && s.trusted.Validate(
		trustedDeviceToken, credentials.ID, credentials.AuthVersion, userAgent,
	) {
		return s.createSessionGrant(ctx, credentials, userAgent, ipAddress)
	}
	return s.beginMFAChallenge(ctx, credentials)
}

func (s *StaffAuthenticationService) verifyDummyPassword(password string) error {
	if s == nil || s.passwords == nil || s.dummyHash == "" {
		return domain.ErrInvalidState
	}
	_, err := s.passwords.VerifyPassword(password, s.dummyHash)
	return err
}

func (s *StaffAuthenticationService) beginMFAChallenge(
	ctx context.Context,
	credentials domain.StaffCredentials,
) (StaffLoginGrant, error) {
	token, digest, err := s.tokens.NewToken()
	if err != nil {
		return StaffLoginGrant{}, err
	}
	if !validOpaqueToken(token) || digest == ([32]byte{}) || digest != s.tokens.HashToken(token) {
		return StaffLoginGrant{}, domain.ErrInvalidState
	}
	challenge := domain.StaffMFAChallenge{
		StaffID: credentials.ID, AuthVersion: credentials.AuthVersion,
		Type: domain.MFAChallengeLogin, ExpiresAt: s.clock.Now().Add(staffMFAChallengeTTL),
	}
	result := StaffLoginGrant{MFARequired: true, MFAChallengeToken: token}
	if !credentials.MFAEnabled {
		secret, err := newStaffTOTPSecret()
		if err != nil {
			return StaffLoginGrant{}, err
		}
		ciphertext, err := s.cipher.EncryptSecret([]byte(secret))
		if err != nil {
			return StaffLoginGrant{}, err
		}
		challenge.Type = domain.MFAChallengeEnroll
		challenge.PendingSecretCiphertext = ciphertext
		result.MFAEnrollment = true
		result.TOTPSecret = secret
		result.TOTPUri = staffTOTPUri(credentials.Email, secret)
	}
	if err := s.mfa.CreateMFAChallenge(ctx, digest, challenge); err != nil {
		return StaffLoginGrant{}, err
	}
	return result, nil
}

// MFAChallengeEmail performs a read-only challenge-owner lookup for the HTTP
// rate limiter. It does not increment challenge attempts or consume the token.
func (s *StaffAuthenticationService) MFAChallengeEmail(ctx context.Context, challengeToken string) (string, error) {
	if s == nil || s.mfa == nil || s.credentials == nil || s.tokens == nil || !validOpaqueToken(challengeToken) {
		return "", domain.ErrInvalidMFACode
	}
	staffID, err := s.mfa.GetMFAChallengeStaffID(ctx, s.tokens.HashToken(challengeToken))
	if errors.Is(err, domain.ErrNotFound) {
		return "", domain.ErrInvalidMFACode
	}
	if err != nil {
		return "", err
	}
	credentials, err := s.credentials.GetCredentialsByID(ctx, staffID)
	if errors.Is(err, domain.ErrNotFound) {
		return "", domain.ErrInvalidMFACode
	}
	if err != nil {
		return "", err
	}
	if credentials.ID != staffID || credentials.Status != domain.AccountStatusActive {
		return "", domain.ErrInvalidMFACode
	}
	return credentials.Email, nil
}

// VerifyMFA consumes a password-authenticated challenge. The repository
// atomically consumes the TOTP counter or recovery hash together with session
// creation, preventing parallel replay of the same second factor.
func (s *StaffAuthenticationService) VerifyMFA(
	ctx context.Context,
	challengeToken, code, userAgent, ipAddress string,
) (StaffLoginGrant, error) {
	if s == nil || !validOpaqueToken(challengeToken) || len(code) > 64 {
		return StaffLoginGrant{}, domain.ErrInvalidMFACode
	}
	challengeHash := s.tokens.HashToken(challengeToken)
	challenge, err := s.mfa.GetMFAChallenge(ctx, challengeHash)
	if err != nil || !challenge.StaffID.Valid() || challenge.AuthVersion <= 0 ||
		!challenge.ExpiresAt.After(s.clock.Now()) {
		return StaffLoginGrant{}, domain.ErrInvalidMFACode
	}
	credentials, err := s.credentials.GetCredentialsByID(ctx, challenge.StaffID)
	if err != nil || credentials.Status != domain.AccountStatusActive ||
		credentials.AuthVersion != challenge.AuthVersion {
		return StaffLoginGrant{}, domain.ErrInvalidMFACode
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return StaffLoginGrant{}, domain.ErrInvalidMFACode
	}

	sessionToken, sessionHash, err := s.tokens.NewToken()
	if err != nil {
		return StaffLoginGrant{}, err
	}
	csrfToken, csrfHash, err := s.tokens.NewToken()
	if err != nil {
		return StaffLoginGrant{}, err
	}
	if !validOpaqueToken(sessionToken) || !validOpaqueToken(csrfToken) ||
		sessionHash == ([32]byte{}) || csrfHash == ([32]byte{}) ||
		sessionHash != s.tokens.HashToken(sessionToken) || csrfHash != s.tokens.HashToken(csrfToken) {
		return StaffLoginGrant{}, domain.ErrInvalidState
	}
	now := s.clock.Now()
	session := domain.StaffSession{
		StaffID: credentials.ID, AuthVersion: credentials.AuthVersion,
		TokenHash: sessionHash, CSRFTokenHash: csrfHash,
		ExpiresAt: now.Add(staffSessionTTL),
		UserAgent: normalizeStaffUserAgent(userAgent), IPAddress: normalizeIPAddress(ipAddress),
	}
	result := StaffLoginGrant{
		Principal: staffPrincipal(credentials), SessionToken: sessionToken,
		CSRFToken: csrfToken, ExpiresAt: session.ExpiresAt,
	}
	issueTrustedDevice := func(authVersion int64) error {
		token, expiresAt, issueErr := s.trusted.Issue(credentials.ID, authVersion, userAgent)
		if issueErr != nil {
			return issueErr
		}
		result.TrustedDeviceToken = token
		result.TrustedDeviceExpiresAt = expiresAt
		return nil
	}

	switch challenge.Type {
	case domain.MFAChallengeEnroll:
		secretText, err := s.cipher.DecryptSecret(challenge.PendingSecretCiphertext)
		if err != nil {
			return StaffLoginGrant{}, err
		}
		secret, err := decodeStaffTOTPSecret(secretText)
		if err != nil {
			return StaffLoginGrant{}, domain.ErrInvalidMFACode
		}
		counter, valid := verifyStaffTOTP(secret, code, now)
		if !valid {
			return StaffLoginGrant{}, domain.ErrInvalidMFACode
		}
		recoveryCodes, recoveryHashes, err := newStaffMFARecoveryCodes()
		if err != nil {
			return StaffLoginGrant{}, err
		}
		// Completing enrollment increments auth_version in the same transaction.
		if err := issueTrustedDevice(credentials.AuthVersion + 1); err != nil {
			return StaffLoginGrant{}, err
		}
		if err := s.mfa.CompleteMFAEnrollment(
			ctx, challengeHash, credentials.ID, challenge.PendingSecretCiphertext,
			counter, recoveryHashes, session,
		); err != nil {
			if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
				return StaffLoginGrant{}, domain.ErrInvalidMFACode
			}
			return StaffLoginGrant{}, err
		}
		result.RecoveryCodes = recoveryCodes
		return result, nil

	case domain.MFAChallengeLogin:
		if !credentials.MFAEnabled {
			return StaffLoginGrant{}, domain.ErrInvalidMFACode
		}
		// Recovery codes do not depend on decrypting the TOTP seed. The database
		// consumes a matching hash exactly once in the same transaction as login.
		if recoveryHash, valid := hashStaffMFARecoveryCode(code); valid {
			if err := issueTrustedDevice(credentials.AuthVersion); err != nil {
				return StaffLoginGrant{}, err
			}
			err := s.mfa.CompleteMFALogin(ctx, challengeHash, credentials.ID, nil, &recoveryHash, session)
			if err == nil {
				return result, nil
			}
			if !errors.Is(err, domain.ErrNotFound) {
				return StaffLoginGrant{}, err
			}
		}
		ciphertext, err := s.mfa.GetMFASecretCiphertext(ctx, credentials.ID)
		if err != nil {
			return StaffLoginGrant{}, err
		}
		secretText, err := s.cipher.DecryptSecret(ciphertext)
		if err != nil {
			return StaffLoginGrant{}, err
		}
		secret, err := decodeStaffTOTPSecret(secretText)
		if err != nil {
			return StaffLoginGrant{}, domain.ErrInvalidMFACode
		}
		counter, valid := verifyStaffTOTP(secret, code, now)
		if !valid {
			return StaffLoginGrant{}, domain.ErrInvalidMFACode
		}
		if err := issueTrustedDevice(credentials.AuthVersion); err != nil {
			return StaffLoginGrant{}, err
		}
		if err := s.mfa.CompleteMFALogin(ctx, challengeHash, credentials.ID, &counter, nil, session); err != nil {
			if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
				return StaffLoginGrant{}, domain.ErrInvalidMFACode
			}
			return StaffLoginGrant{}, err
		}
		return result, nil
	default:
		return StaffLoginGrant{}, domain.ErrInvalidMFACode
	}
}

func (s *StaffAuthenticationService) createSessionGrant(
	ctx context.Context,
	credentials domain.StaffCredentials,
	userAgent, ipAddress string,
) (StaffLoginGrant, error) {
	sessionToken, sessionHash, err := s.tokens.NewToken()
	if err != nil {
		return StaffLoginGrant{}, err
	}
	csrfToken, csrfHash, err := s.tokens.NewToken()
	if err != nil {
		return StaffLoginGrant{}, err
	}
	if !validOpaqueToken(sessionToken) || !validOpaqueToken(csrfToken) ||
		sessionHash == ([32]byte{}) || csrfHash == ([32]byte{}) ||
		sessionHash != s.tokens.HashToken(sessionToken) || csrfHash != s.tokens.HashToken(csrfToken) {
		return StaffLoginGrant{}, domain.ErrInvalidState
	}
	expiresAt := s.clock.Now().Add(staffSessionTTL)
	session := domain.StaffSession{
		StaffID: credentials.ID, AuthVersion: credentials.AuthVersion,
		TokenHash: sessionHash, CSRFTokenHash: csrfHash, ExpiresAt: expiresAt,
		UserAgent: normalizeStaffUserAgent(userAgent), IPAddress: normalizeIPAddress(ipAddress),
	}
	if err := s.sessions.CreateSession(ctx, session); err != nil {
		return StaffLoginGrant{}, err
	}
	return StaffLoginGrant{
		Principal: staffPrincipal(credentials), SessionToken: sessionToken,
		CSRFToken: csrfToken, ExpiresAt: expiresAt,
	}, nil
}

func staffPrincipal(credentials domain.StaffCredentials) domain.StaffPrincipal {
	return domain.StaffPrincipal{
		ID: credentials.ID, DisplayName: credentials.DisplayName, Email: credentials.Email,
		Roles:              append([]domain.StaffRole(nil), credentials.Roles...),
		MustChangePassword: credentials.MustChangePassword,
		MFAAuthenticated:   true,
	}
}

func (s *StaffAuthenticationService) AuthenticateSession(ctx context.Context, token string) (domain.StaffSessionState, error) {
	hash, err := sessionTokenHash(token, s.tokens)
	if err != nil {
		return domain.StaffSessionState{}, domain.ErrInvalidSession
	}
	principal, expiresAt, lastSeenAt, csrfHash, err := s.sessions.GetActiveSessionByTokenHash(ctx, hash)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidInput) {
		return domain.StaffSessionState{}, domain.ErrInvalidSession
	}
	if err != nil {
		return domain.StaffSessionState{}, err
	}
	now := s.clock.Now()
	if !principal.ID.Valid() || strings.TrimSpace(principal.Email) == "" ||
		!principal.MFAAuthenticated || expiresAt.IsZero() || !expiresAt.After(now) ||
		lastSeenAt.IsZero() || now.Sub(lastSeenAt) >= staffIdleTimeout(principal) ||
		csrfHash == ([32]byte{}) {
		return domain.StaffSessionState{}, domain.ErrInvalidSession
	}
	return domain.StaffSessionState{Principal: principal, ExpiresAt: expiresAt, LastSeenAt: lastSeenAt}, nil
}

func (s *StaffAuthenticationService) ValidateCSRFToken(ctx context.Context, sessionToken, csrfToken string) error {
	if !validOpaqueToken(csrfToken) {
		return domain.ErrUnauthenticated
	}
	if _, err := s.AuthenticateSession(ctx, sessionToken); err != nil {
		return err
	}
	hash, err := sessionTokenHash(sessionToken, s.tokens)
	if err != nil {
		return domain.ErrInvalidSession
	}
	_, _, _, expectedCSRFHash, err := s.sessions.GetActiveSessionByTokenHash(ctx, hash)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidInput) {
		return domain.ErrInvalidSession
	}
	if err != nil {
		return err
	}
	actual := s.tokens.HashToken(csrfToken)
	if subtle.ConstantTimeCompare(expectedCSRFHash[:], actual[:]) != 1 {
		return domain.ErrUnauthenticated
	}
	return nil
}

// TouchSession is intentionally invoked by the HTTP adapter only after its
// origin and CSRF checks. PostgreSQL independently refuses to revive idle sessions.
func (s *StaffAuthenticationService) TouchSession(ctx context.Context, token string) error {
	state, err := s.AuthenticateSession(ctx, token)
	if err != nil {
		return err
	}
	hash, err := sessionTokenHash(token, s.tokens)
	if err != nil {
		return domain.ErrInvalidSession
	}
	if err := s.sessions.TouchSessionByTokenHash(ctx, hash, staffIdleTimeout(state.Principal)); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidInput) {
			return domain.ErrInvalidSession
		}
		return err
	}
	return nil
}

func (s *StaffAuthenticationService) Logout(ctx context.Context, token string) error {
	hash, err := sessionTokenHash(token, s.tokens)
	if err != nil {
		// Logout remains idempotent for empty, absent or malformed cookies.
		return nil
	}
	return s.sessions.RevokeSessionByTokenHash(ctx, hash)
}

func (s *StaffAuthenticationService) ChangePassword(
	ctx context.Context,
	staffID domain.StaffID,
	currentPassword, newPassword string,
) error {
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
	if credentials.Status != domain.AccountStatusActive || credentials.PasswordHash == "" {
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

func (s *StaffAuthenticationService) ListSessions(
	ctx context.Context,
	staffID domain.StaffID,
	currentSessionToken string,
) ([]domain.StaffSessionInfo, error) {
	state, err := s.AuthenticateSession(ctx, currentSessionToken)
	if err != nil || state.Principal.ID != staffID {
		return nil, domain.ErrInvalidSession
	}
	hash, err := sessionTokenHash(currentSessionToken, s.tokens)
	if err != nil {
		return nil, domain.ErrInvalidSession
	}
	return s.sessions.ListActiveSessions(ctx, staffID, hash, staffIdleTimeout(state.Principal))
}

func (s *StaffAuthenticationService) RevokeSession(
	ctx context.Context,
	staffID domain.StaffID,
	sessionID int64,
	currentSessionToken string,
) (bool, error) {
	if !staffID.Valid() || sessionID <= 0 {
		return false, domain.ErrInvalidInput
	}
	if _, err := s.currentSessionForStaff(ctx, staffID, currentSessionToken); err != nil {
		return false, err
	}
	hash, _ := sessionTokenHash(currentSessionToken, s.tokens)
	return s.sessions.RevokeSessionByID(ctx, staffID, sessionID, hash)
}

func (s *StaffAuthenticationService) RevokeOtherSessions(
	ctx context.Context,
	staffID domain.StaffID,
	currentSessionToken string,
) (int64, error) {
	if !staffID.Valid() {
		return 0, domain.ErrInvalidInput
	}
	if _, err := s.currentSessionForStaff(ctx, staffID, currentSessionToken); err != nil {
		return 0, err
	}
	hash, _ := sessionTokenHash(currentSessionToken, s.tokens)
	return s.sessions.RevokeOtherSessions(ctx, staffID, hash)
}

func (s *StaffAuthenticationService) currentSessionForStaff(
	ctx context.Context,
	staffID domain.StaffID,
	token string,
) (domain.StaffSessionState, error) {
	state, err := s.AuthenticateSession(ctx, token)
	if err != nil || state.Principal.ID != staffID {
		return domain.StaffSessionState{}, domain.ErrInvalidSession
	}
	return state, nil
}

func sessionTokenHash(token string, tokens ports.OpaqueTokenManager) ([32]byte, error) {
	if tokens == nil || !validOpaqueToken(token) {
		return [32]byte{}, domain.ErrInvalidSession
	}
	return tokens.HashToken(token), nil
}

func validOpaqueToken(token string) bool {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return false
	}
	return base64.RawURLEncoding.EncodeToString(raw) == token
}

func staffIdleTimeout(principal domain.StaffPrincipal) time.Duration {
	if principal.HasRole(domain.StaffRoleAdministrator) {
		return staffAdministratorIdleTimeout
	}
	return staffDefaultIdleTimeout
}

func normalizeStaffUserAgent(value string) string {
	value = strings.ToValidUTF8(strings.TrimSpace(value), "")
	runes := []rune(value)
	if len(runes) > 512 {
		value = string(runes[:512])
	}
	return value
}

func normalizeIPAddress(value string) string {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil {
		return ""
	}
	return ip.String()
}

func newStaffTOTPSecret() (string, error) {
	secret := make([]byte, 20)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret), nil
}

func decodeStaffTOTPSecret(encoded []byte) ([]byte, error) {
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(string(encoded))
	if err != nil || len(secret) != 20 {
		return nil, errors.New("invalid TOTP secret")
	}
	return secret, nil
}

func staffTOTPUri(email, secret string) string {
	label := url.QueryEscape("Слово:" + email)
	issuer := url.QueryEscape("Слово")
	return "otpauth://totp/" + label + "?secret=" + secret +
		"&issuer=" + issuer + "&algorithm=SHA1&digits=6&period=30"
}

// verifyStaffTOTP accepts the current or immediately previous 30-second
// interval, but never accepts a future interval. Current interval wins on
// the extremely unlikely event of a six-digit collision.
func verifyStaffTOTP(secret []byte, candidate string, now time.Time) (int64, bool) {
	candidate = strings.TrimSpace(candidate)
	if len(candidate) != 6 {
		return 0, false
	}
	for _, char := range candidate {
		if char < '0' || char > '9' {
			return 0, false
		}
	}
	current := now.Unix() / int64(staffMFATOTPPeriod/time.Second)
	for offset := int64(0); offset >= -1; offset-- {
		counter := current + offset
		if counter < 0 {
			continue
		}
		expected := staffTOTPCode(secret, counter)
		if hmac.Equal([]byte(expected), []byte(candidate)) {
			return counter, true
		}
	}
	return 0, false
}

func staffTOTPCode(secret []byte, counter int64) string {
	var message [8]byte
	binary.BigEndian.PutUint64(message[:], uint64(counter))
	mac := hmac.New(sha1.New, secret)
	_, _ = mac.Write(message[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 |
		(uint32(sum[offset+1])&0xff)<<16 |
		(uint32(sum[offset+2])&0xff)<<8 |
		(uint32(sum[offset+3]) & 0xff)
	return fmt.Sprintf("%06d", value%1_000_000)
}

func newStaffMFARecoveryCodes() ([]string, [][32]byte, error) {
	codes := make([]string, 0, staffMFARecoveryCodeCount)
	hashes := make([][32]byte, 0, staffMFARecoveryCodeCount)
	for i := 0; i < staffMFARecoveryCodeCount; i++ {
		raw := make([]byte, 10)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		plain := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
		code := plain[:4] + "-" + plain[4:8] + "-" + plain[8:12] + "-" + plain[12:]
		digest, ok := hashStaffMFARecoveryCode(code)
		if !ok {
			return nil, nil, domain.ErrInvalidState
		}
		codes = append(codes, code)
		hashes = append(hashes, digest)
	}
	return codes, hashes, nil
}

func hashStaffMFARecoveryCode(code string) ([32]byte, bool) {
	var zero [32]byte
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(normalized) != 16 {
		return zero, false
	}
	for _, char := range normalized {
		if !((char >= 'A' && char <= 'Z') || (char >= '2' && char <= '7')) {
			return zero, false
		}
	}
	return sha256.Sum256([]byte(normalized)), true
}
