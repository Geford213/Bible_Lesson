package application

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type staffPasswordHasherStub struct{}

func (staffPasswordHasherStub) HashPassword(password string) (string, error) {
	return "test-hash:" + password, nil
}
func (staffPasswordHasherStub) VerifyPassword(password, encodedHash string) (bool, error) {
	return encodedHash == "test-hash:"+password, nil
}

type staffOpaqueTokensStub struct{ next byte }

func (t *staffOpaqueTokensStub) NewToken() (string, [32]byte, error) {
	t.next++
	var raw [32]byte
	raw[0] = t.next
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	return token, sha256.Sum256([]byte(token)), nil
}
func (t *staffOpaqueTokensStub) HashToken(token string) [32]byte {
	return sha256.Sum256([]byte(token))
}

type staffCredentialsRepositoryStub struct {
	credentials domain.StaffCredentials
	lookupErr   error
	byIDErr     error
}

func (r *staffCredentialsRepositoryStub) GetCredentialsByEmail(context.Context, string) (domain.StaffCredentials, error) {
	return r.credentials, r.lookupErr
}
func (r *staffCredentialsRepositoryStub) GetCredentialsByID(context.Context, domain.StaffID) (domain.StaffCredentials, error) {
	return r.credentials, r.byIDErr
}
func (r *staffCredentialsRepositoryStub) UpdatePasswordAndRevokeSessions(context.Context, domain.StaffID, string) error {
	return nil
}

type staffSessionsRepositoryStub struct {
	created    []domain.StaffSession
	principal  domain.StaffPrincipal
	expiresAt  time.Time
	lastSeenAt time.Time
	csrfHash   [32]byte
}

func (r *staffSessionsRepositoryStub) CreateSession(_ context.Context, session domain.StaffSession) error {
	r.created = append(r.created, session)
	return nil
}
func (r *staffSessionsRepositoryStub) GetActiveSessionByTokenHash(context.Context, [32]byte) (domain.StaffPrincipal, time.Time, time.Time, [32]byte, error) {
	return r.principal, r.expiresAt, r.lastSeenAt, r.csrfHash, nil
}
func (r *staffSessionsRepositoryStub) TouchSessionByTokenHash(context.Context, [32]byte, time.Duration) error {
	return nil
}
func (r *staffSessionsRepositoryStub) RevokeSessionByTokenHash(context.Context, [32]byte) error {
	return nil
}
func (r *staffSessionsRepositoryStub) ListActiveSessions(context.Context, domain.StaffID, [32]byte, time.Duration) ([]domain.StaffSessionInfo, error) {
	return nil, nil
}
func (r *staffSessionsRepositoryStub) RevokeSessionByID(context.Context, domain.StaffID, int64, [32]byte) (bool, error) {
	return false, nil
}
func (r *staffSessionsRepositoryStub) RevokeOtherSessions(context.Context, domain.StaffID, [32]byte) (int64, error) {
	return 0, nil
}

type staffMFARepositoryStub struct {
	challenge     domain.StaffMFAChallenge
	challengeHash [32]byte
}

func (r *staffMFARepositoryStub) CreateMFAChallenge(_ context.Context, hash [32]byte, challenge domain.StaffMFAChallenge) error {
	r.challengeHash, r.challenge = hash, challenge
	return nil
}
func (r *staffMFARepositoryStub) GetMFAChallenge(context.Context, [32]byte) (domain.StaffMFAChallenge, error) {
	return r.challenge, nil
}
func (r *staffMFARepositoryStub) GetMFAChallengeStaffID(context.Context, [32]byte) (domain.StaffID, error) {
	return r.challenge.StaffID, nil
}
func (r *staffMFARepositoryStub) GetMFASecretCiphertext(context.Context, domain.StaffID) ([]byte, error) {
	return nil, domain.ErrNotFound
}
func (r *staffMFARepositoryStub) CompleteMFAEnrollment(context.Context, [32]byte, domain.StaffID, []byte, int64, [][32]byte, domain.StaffSession) error {
	return nil
}
func (r *staffMFARepositoryStub) CompleteMFALogin(context.Context, [32]byte, domain.StaffID, *int64, *[32]byte, domain.StaffSession) error {
	return nil
}
func (r *staffMFARepositoryStub) RecordStaffMFAReauthentication(context.Context, domain.StaffID, [32]byte, int64, int64) error {
	return nil
}
func (r *staffMFARepositoryStub) GetStaffMFAStatus(context.Context, domain.StaffID) (domain.StaffMFAStatus, error) {
	return domain.StaffMFAStatus{}, nil
}
func (r *staffMFARepositoryStub) StartStaffMFADeviceRotation(context.Context, domain.StaffID, [32]byte, int64, []byte, time.Time) (int64, error) {
	return 0, nil
}
func (r *staffMFARepositoryStub) GetStaffMFADeviceRotation(context.Context, domain.StaffID, int64) (domain.StaffMFADeviceRotation, error) {
	return domain.StaffMFADeviceRotation{}, domain.ErrNotFound
}
func (r *staffMFARepositoryStub) CompleteStaffMFADeviceRotation(context.Context, domain.StaffID, int64, [32]byte, int64, [][32]byte) error {
	return nil
}
func (r *staffMFARepositoryStub) CancelStaffMFADeviceRotation(context.Context, domain.StaffID, int64, [32]byte) error {
	return nil
}
func (r *staffMFARepositoryStub) RotateStaffMFARecoveryCodes(context.Context, domain.StaffID, int64, [32]byte, [][32]byte) error {
	return nil
}

type staffMFACipherStub struct{}

func (staffMFACipherStub) EncryptSecret(secret []byte) ([]byte, error) {
	return append([]byte("encrypted:"), secret...), nil
}
func (staffMFACipherStub) DecryptSecret(ciphertext []byte) ([]byte, error) {
	const prefix = "encrypted:"
	if len(ciphertext) <= len(prefix) || string(ciphertext[:len(prefix)]) != prefix {
		return nil, errors.New("invalid test ciphertext")
	}
	return append([]byte(nil), ciphertext[len(prefix):]...), nil
}

type staffTrustedDeviceTokensStub struct{ valid bool }

func (m staffTrustedDeviceTokensStub) Issue(domain.StaffID, int64, string) (string, time.Time, error) {
	return "trusted-device", time.Now().Add(72 * time.Hour), nil
}
func (m staffTrustedDeviceTokensStub) Validate(string, domain.StaffID, int64, string) bool {
	return m.valid
}

func newStaffAuthenticationServiceForTest(
	t *testing.T,
	credentials *staffCredentialsRepositoryStub,
	sessions *staffSessionsRepositoryStub,
	mfa *staffMFARepositoryStub,
	trusted staffTrustedDeviceTokensStub,
	now time.Time,
) *StaffAuthenticationService {
	t.Helper()
	service, err := NewStaffAuthenticationService(
		credentials, sessions, mfa, staffPasswordHasherStub{},
		&staffOpaqueTokensStub{}, staffMFACipherStub{}, trusted, fixedClock{now: now},
	)
	if err != nil {
		t.Fatalf("NewStaffAuthenticationService() error = %v", err)
	}
	return service
}

func TestStaffLoginRequiresPasswordEvenWhenTrustedDeviceIsValid(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	credentials := &staffCredentialsRepositoryStub{credentials: domain.StaffCredentials{
		ID: 42, AuthVersion: 3, DisplayName: "Curator", Email: "curator@example.com",
		PasswordHash: "test-hash:correct-password", Status: domain.AccountStatusActive,
		MFAEnabled: true, Roles: []domain.StaffRole{domain.StaffRoleCurator},
	}}
	sessions := &staffSessionsRepositoryStub{}
	service := newStaffAuthenticationServiceForTest(
		t, credentials, sessions, &staffMFARepositoryStub{},
		staffTrustedDeviceTokensStub{valid: true}, now,
	)

	if _, err := service.Login(context.Background(), credentials.credentials.Email, "wrong-password", "trusted", "Browser/1", "192.0.2.1"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("Login() with wrong password error = %v, want ErrInvalidCredentials", err)
	}
	if len(sessions.created) != 0 {
		t.Fatal("wrong password must not create a session even when the trusted-device token is valid")
	}

	grant, err := service.Login(context.Background(), credentials.credentials.Email, "correct-password", "trusted", "Browser/1", "192.0.2.1")
	if err != nil {
		t.Fatalf("Login() with valid password and trusted device error = %v", err)
	}
	if grant.MFARequired || grant.SessionToken == "" || grant.CSRFToken == "" || len(sessions.created) != 1 {
		t.Fatal("valid trusted-device login should create exactly one session without another MFA challenge")
	}
	if sessions.created[0].AuthVersion != credentials.credentials.AuthVersion {
		t.Fatalf("session auth_version = %d, want %d", sessions.created[0].AuthVersion, credentials.credentials.AuthVersion)
	}
}

func TestStaffLoginStartsMFAEnrollmentWithoutCreatingSession(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	credentials := &staffCredentialsRepositoryStub{credentials: domain.StaffCredentials{
		ID: 7, AuthVersion: 1, DisplayName: "New staff", Email: "new@example.com",
		PasswordHash: "test-hash:correct-password", Status: domain.AccountStatusActive,
		MFAEnabled: false, Roles: []domain.StaffRole{domain.StaffRoleCurator},
	}}
	sessions := &staffSessionsRepositoryStub{}
	mfa := &staffMFARepositoryStub{}
	service := newStaffAuthenticationServiceForTest(
		t, credentials, sessions, mfa, staffTrustedDeviceTokensStub{}, now,
	)

	grant, err := service.Login(context.Background(), credentials.credentials.Email, "correct-password", "", "Browser/1", "192.0.2.2")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if !grant.MFARequired || !grant.MFAEnrollment || grant.MFAChallengeToken == "" ||
		grant.TOTPSecret == "" || grant.TOTPUri == "" {
		t.Fatal("staff without MFA must receive an enrollment challenge and TOTP setup data")
	}
	if len(sessions.created) != 0 {
		t.Fatal("password-only login must not create a staff session before MFA enrollment is verified")
	}
	if mfa.challenge.Type != domain.MFAChallengeEnroll || mfa.challenge.AuthVersion != credentials.credentials.AuthVersion {
		t.Fatalf("unexpected MFA challenge: %+v", mfa.challenge)
	}
	if !mfa.challenge.ExpiresAt.Equal(now.Add(staffMFAChallengeTTL)) {
		t.Fatalf("MFA challenge expiry = %s, want %s", mfa.challenge.ExpiresAt, now.Add(staffMFAChallengeTTL))
	}
	if len(mfa.challenge.PendingSecretCiphertext) == 0 {
		t.Fatal("pending TOTP seed must be encrypted before persistence")
	}
}
