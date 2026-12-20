package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

var (
	ErrInvalidMFACode  = errors.New("invalid or expired staff MFA challenge")
	errInvalidMFAStore = errors.New("staff MFA storage is unavailable")
)

const (
	staffMFAChallengeTTL      = 5 * time.Minute
	staffMFARecoveryCodeCount = 10
	staffMFATOTPPeriod        = 30 * time.Second
)

type staffMFAStore interface {
	CreateMFAChallenge(context.Context, [32]byte, domain.StaffMFAChallenge) error
	GetMFAChallenge(context.Context, [32]byte) (domain.StaffMFAChallenge, error)
	GetMFAChallengeStaffID(context.Context, [32]byte) (int64, error)
	GetMFASecretCiphertext(context.Context, int64) ([]byte, error)
	CompleteMFAEnrollment(context.Context, [32]byte, int64, []byte, int64, [][32]byte, domain.StaffSession) error
	CompleteMFALogin(context.Context, [32]byte, int64, *int64, *[32]byte, domain.StaffSession) error
}

// NewStaffAuthServiceWithMFA creates the production authenticator. The independent
// 32-byte key encrypts TOTP seeds at rest and must be kept stable across restarts.
func NewStaffAuthServiceWithMFA(store StaffAuthStore, encryptionKey []byte) (*StaffAuthService, error) {
	if len(encryptionKey) != 32 {
		return nil, errors.New("STAFF_MFA_ENCRYPTION_KEY must decode to exactly 32 bytes")
	}
	if _, ok := store.(staffMFAStore); !ok {
		return nil, errInvalidMFAStore
	}
	dummyHash, err := loadStaffDummyPasswordHash()
	if err != nil {
		return nil, fmt.Errorf("initialize dummy staff password hash: %w", err)
	}
	return &StaffAuthService{
		store: store, now: time.Now, mfaEncryptionKey: append([]byte(nil), encryptionKey...),
		passwordVerifier: auth.VerifyPassword, dummyPasswordHash: dummyHash,
	}, nil
}

func (s *StaffAuthService) beginMFAChallenge(ctx context.Context, credentials domain.StaffCredentials) (StaffLoginResult, error) {
	store, ok := s.store.(staffMFAStore)
	if !ok || len(s.mfaEncryptionKey) != 32 {
		return StaffLoginResult{}, errInvalidMFAStore
	}
	token, digest, err := auth.NewSessionToken()
	if err != nil {
		return StaffLoginResult{}, err
	}
	challenge := domain.StaffMFAChallenge{
		StaffID: credentials.ID, AuthVersion: credentials.AuthVersion,
		Type: "login", ExpiresAt: s.now().Add(staffMFAChallengeTTL),
	}
	result := StaffLoginResult{MFARequired: true, MFAChallengeToken: token}
	if !credentials.MFAEnabled {
		secret, err := newStaffTOTPSecret()
		if err != nil {
			return StaffLoginResult{}, err
		}
		ciphertext, err := encryptStaffMFASecret(s.mfaEncryptionKey, secret)
		if err != nil {
			return StaffLoginResult{}, err
		}
		challenge.Type = "enroll"
		challenge.PendingSecretCiphertext = ciphertext
		result.MFAEnrollment = true
		result.TOTPSecret = secret
		result.TOTPUri = staffTOTPUri(credentials.Email, secret)
	}
	if err := store.CreateMFAChallenge(ctx, digest, challenge); err != nil {
		return StaffLoginResult{}, err
	}
	return result, nil
}

// MFAChallengeEmail resolves the active account associated with a password-authenticated
// challenge without validating or consuming the second factor. The token is random
// and opaque; callers must never return the resolved email to an unauthenticated client.
func (s *StaffAuthService) MFAChallengeEmail(ctx context.Context, challengeToken string) (string, error) {
	store, ok := s.store.(staffMFAStore)
	if !ok {
		return "", errInvalidMFAStore
	}
	if len(challengeToken) != 43 {
		return "", ErrInvalidMFACode
	}
	raw, err := base64.RawURLEncoding.DecodeString(challengeToken)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != challengeToken {
		return "", ErrInvalidMFACode
	}
	staffID, err := store.GetMFAChallengeStaffID(ctx, auth.HashToken(challengeToken))
	if errors.Is(err, domain.ErrNotFound) {
		return "", ErrInvalidMFACode
	}
	if err != nil {
		return "", fmt.Errorf("resolve MFA challenge account: %w", err)
	}
	if staffID <= 0 {
		return "", ErrInvalidMFACode
	}
	credentialsStore, ok := s.store.(staffPasswordStore)
	if !ok {
		return "", errInvalidMFAStore
	}
	credentials, err := credentialsStore.GetCredentialsByID(ctx, staffID)
	if errors.Is(err, domain.ErrNotFound) {
		return "", ErrInvalidMFACode
	}
	if err != nil {
		return "", fmt.Errorf("load MFA challenge account: %w", err)
	}
	if credentials.AccountStatus != "active" {
		return "", ErrInvalidMFACode
	}
	return credentials.Email, nil
}

// VerifyMFA completes a short-lived password-authenticated challenge. A TOTP
// counter is committed atomically with session creation to prevent code replay.
// During first-time enrollment it also returns the only copy of recovery codes.
func (s *StaffAuthService) VerifyMFA(ctx context.Context, challengeToken, code string) (StaffLoginResult, error) {
	return s.verifyMFA(ctx, challengeToken, code, "", "")
}

func (s *StaffAuthService) VerifyMFAWithDevice(
	ctx context.Context,
	challengeToken, code, userAgent, ipAddress string,
) (StaffLoginResult, error) {
	return s.verifyMFA(ctx, challengeToken, code, userAgent, ipAddress)
}

func (s *StaffAuthService) verifyMFA(
	ctx context.Context,
	challengeToken, code, userAgent, ipAddress string,
) (StaffLoginResult, error) {
	store, ok := s.store.(staffMFAStore)
	if !ok || len(s.mfaEncryptionKey) != 32 {
		return StaffLoginResult{}, errInvalidMFAStore
	}
	if len(challengeToken) != 43 || len(code) > 64 {
		return StaffLoginResult{}, ErrInvalidMFACode
	}
	raw, err := base64.RawURLEncoding.DecodeString(challengeToken)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != challengeToken {
		return StaffLoginResult{}, ErrInvalidMFACode
	}
	challengeHash := auth.HashToken(challengeToken)
	challenge, err := store.GetMFAChallenge(ctx, challengeHash)
	if err != nil || challenge.StaffID <= 0 || challenge.AuthVersion <= 0 ||
		!challenge.ExpiresAt.After(s.now()) {
		return StaffLoginResult{}, ErrInvalidMFACode
	}
	code = strings.TrimSpace(code)

	credentialsStore, ok := s.store.(staffPasswordStore)
	if !ok {
		return StaffLoginResult{}, errInvalidMFAStore
	}
	credentials, err := credentialsStore.GetCredentialsByID(ctx, challenge.StaffID)
	if err != nil || credentials.AccountStatus != "active" ||
		credentials.AuthVersion != challenge.AuthVersion {
		return StaffLoginResult{}, ErrInvalidMFACode
	}
	invalidIdentity := StaffLoginResult{StaffID: credentials.ID, Email: credentials.Email}
	if code == "" {
		return invalidIdentity, ErrInvalidMFACode
	}

	var session domain.StaffSession
	sessionToken, csrfToken, session, err := newStaffMFASession(credentials.ID, s.now(), userAgent, ipAddress)
	if err != nil {
		return StaffLoginResult{}, err
	}
	session.AuthVersion = credentials.AuthVersion
	result := StaffLoginResult{
		StaffID: credentials.ID, DisplayName: credentials.DisplayName, Email: credentials.Email,
		Roles: append([]string(nil), credentials.Roles...), MustChangePassword: credentials.MustChangePassword,
		SessionToken: sessionToken, CSRFToken: csrfToken, ExpiresAt: session.ExpiresAt,
	}
	prepareTrustedDevice := func() error {
		token, expiresAt, issueErr := s.issueTrustedDeviceToken(credentials.ID, credentials.AuthVersion, userAgent)
		if issueErr != nil {
			return issueErr
		}
		result.TrustedDeviceToken = token
		result.TrustedDeviceExpiresAt = expiresAt
		return nil
	}

	if challenge.Type == "enroll" {
		secret, err := decryptStaffMFASecret(s.mfaEncryptionKey, challenge.PendingSecretCiphertext)
		if err != nil {
			return StaffLoginResult{}, err
		}
		counter, valid := verifyStaffTOTP(secret, code, s.now())
		if !valid {
			return invalidIdentity, ErrInvalidMFACode
		}
		recoveryCodes, recoveryHashes, err := newStaffMFARecoveryCodes()
		if err != nil {
			return StaffLoginResult{}, err
		}
		// Enrollment increments auth_version, so sign the cookie against the
		// post-enrollment version. This also invalidates any older device token.
		token, expiresAt, issueErr := s.issueTrustedDeviceToken(
			credentials.ID, credentials.AuthVersion+1, userAgent,
		)
		if issueErr != nil {
			return StaffLoginResult{}, issueErr
		}
		result.TrustedDeviceToken = token
		result.TrustedDeviceExpiresAt = expiresAt
		if err := store.CompleteMFAEnrollment(ctx, challengeHash, credentials.ID,
			challenge.PendingSecretCiphertext, counter, recoveryHashes, session); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return invalidIdentity, ErrInvalidMFACode
			}
			return StaffLoginResult{}, err
		}
		result.RecoveryCodes = recoveryCodes
		return result, nil
	}

	if challenge.Type != "login" || !credentials.MFAEnabled {
		return invalidIdentity, ErrInvalidMFACode
	}
	// Recovery codes are independent of the encrypted TOTP seed. Check them
	// first so a valid one-time code can still recover access if the encryption
	// key is temporarily unavailable; the repository consumes it atomically.
	if recoveryHash, valid := hashStaffMFARecoveryCode(code); valid {
		if err := prepareTrustedDevice(); err != nil {
			return StaffLoginResult{}, err
		}
		if err := store.CompleteMFALogin(ctx, challengeHash, credentials.ID, nil, &recoveryHash, session); err == nil {
			return result, nil
		} else if !errors.Is(err, domain.ErrNotFound) {
			return StaffLoginResult{}, err
		}
	}

	secretCiphertext, err := store.GetMFASecretCiphertext(ctx, credentials.ID)
	if err != nil {
		return invalidIdentity, ErrInvalidMFACode
	}
	secret, err := decryptStaffMFASecret(s.mfaEncryptionKey, secretCiphertext)
	if err != nil {
		return StaffLoginResult{}, err
	}
	if counter, valid := verifyStaffTOTP(secret, code, s.now()); valid {
		if err := prepareTrustedDevice(); err != nil {
			return StaffLoginResult{}, err
		}
		if err := store.CompleteMFALogin(ctx, challengeHash, credentials.ID, &counter, nil, session); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return invalidIdentity, ErrInvalidMFACode
			}
			return StaffLoginResult{}, err
		}
		return result, nil
	}
	return invalidIdentity, ErrInvalidMFACode
}

func newStaffMFASession(staffID int64, now time.Time, userAgent, ipAddress string) (string, string, domain.StaffSession, error) {
	sessionToken, sessionDigest, err := auth.NewSessionToken()
	if err != nil {
		return "", "", domain.StaffSession{}, err
	}
	csrfToken, csrfDigest, err := auth.NewSessionToken()
	if err != nil {
		return "", "", domain.StaffSession{}, err
	}
	expiresAt := now.Add(staffSessionTTL)
	return sessionToken, csrfToken, domain.StaffSession{
		StaffID: staffID, TokenHash: sessionDigest, CSRFTokenHash: csrfDigest, ExpiresAt: expiresAt,
		UserAgent: userAgent, IPAddress: ipAddress,
	}, nil
}

func newStaffTOTPSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate staff TOTP secret: %w", err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), nil
}

func staffTOTPUri(email, secret string) string {
	label := url.QueryEscape("Слово:" + email)
	issuer := url.QueryEscape("Слово")
	return "otpauth://totp/" + label + "?secret=" + secret +
		"&issuer=" + issuer + "&algorithm=SHA1&digits=6&period=30"
}

func verifyStaffTOTP(secret []byte, candidate string, now time.Time) (int64, bool) {
	if len(candidate) != 6 {
		return 0, false
	}
	for _, r := range candidate {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	current := now.Unix() / int64(staffMFATOTPPeriod/time.Second)
	// Accept the current 30-second step and one immediately previous step for
	// a device clock that is slightly behind the server. Never accept future codes.
	// Prefer the current interval if a six-digit code collides with the
	// immediately previous interval. Never accept a future interval.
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

func encryptStaffMFASecret(key []byte, secret string) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return append(nonce, gcm.Seal(nil, nonce, []byte(secret), []byte("staff-mfa-totp-v1"))...), nil
}

func decryptStaffMFASecret(key, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < gcm.NonceSize()+gcm.Overhead()+16 {
		return nil, errors.New("encrypted staff MFA secret is malformed")
	}
	nonce := ciphertext[:gcm.NonceSize()]
	plaintext, err := gcm.Open(nil, nonce, ciphertext[gcm.NonceSize():], []byte("staff-mfa-totp-v1"))
	if err != nil {
		return nil, errors.New("cannot decrypt staff MFA secret")
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(string(plaintext))
	if err != nil || len(decoded) != 20 {
		return nil, errors.New("staff MFA secret has invalid encoding")
	}
	return decoded, nil
}

func newStaffMFARecoveryCodes() ([]string, [][32]byte, error) {
	codes := make([]string, 0, staffMFARecoveryCodeCount)
	hashes := make([][32]byte, 0, staffMFARecoveryCodeCount)
	for i := 0; i < staffMFARecoveryCodeCount; i++ {
		raw := make([]byte, 10)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, fmt.Errorf("generate staff MFA recovery code: %w", err)
		}
		plain := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
		codes = append(codes, plain[:4]+"-"+plain[4:8]+"-"+plain[8:12]+"-"+plain[12:])
		digest, ok := hashStaffMFARecoveryCode(plain)
		if !ok {
			return nil, nil, errors.New("generated staff MFA recovery code is invalid")
		}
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
	for _, r := range normalized {
		if !((r >= 'A' && r <= 'Z') || (r >= '2' && r <= '7')) {
			return zero, false
		}
	}
	return sha256.Sum256([]byte(normalized)), true
}

// IsStaffMFARecoveryCode reports whether an input has the canonical recovery-code
// format. It does not validate the code against stored hashes or consume it.
func IsStaffMFARecoveryCode(code string) bool {
	_, valid := hashStaffMFARecoveryCode(code)
	return valid
}
