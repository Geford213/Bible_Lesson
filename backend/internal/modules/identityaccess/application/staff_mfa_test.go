package application

import (
	"context"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type staffMFATestClock struct {
	now time.Time
}

func (c staffMFATestClock) Now() time.Time { return c.now }

type staffMFAApplicationRepositoryStub struct {
	secretCiphertext []byte
	rotation         domain.StaffMFADeviceRotation

	startCalls       int
	startStaffID     domain.StaffID
	startSessionHash [32]byte
	startCounter     int64
	startCiphertext  []byte
	startExpiresAt   time.Time
	startErr         error

	getRotationCalls int
	getRotationErr   error

	completeCalls       int
	completeStaffID     domain.StaffID
	completeRotationID  int64
	completeSessionHash [32]byte
	completeCounter     int64
	completeHashes      [][32]byte
	completeErr         error

	reauthCalls       int
	reauthStaffID     domain.StaffID
	reauthSessionHash [32]byte
	reauthAuthVersion int64
	reauthCounter     int64
	reauthErr         error
	lastCounter       int64
	counterUsed       bool

	rotateCalls int
}

func (r *staffMFAApplicationRepositoryStub) CreateMFAChallenge(context.Context, [32]byte, domain.StaffMFAChallenge) error {
	return nil
}
func (r *staffMFAApplicationRepositoryStub) GetMFAChallenge(context.Context, [32]byte) (domain.StaffMFAChallenge, error) {
	return domain.StaffMFAChallenge{}, domain.ErrNotFound
}
func (r *staffMFAApplicationRepositoryStub) GetMFAChallengeStaffID(context.Context, [32]byte) (domain.StaffID, error) {
	return 0, domain.ErrNotFound
}
func (r *staffMFAApplicationRepositoryStub) GetMFASecretCiphertext(context.Context, domain.StaffID) ([]byte, error) {
	if len(r.secretCiphertext) == 0 {
		return nil, domain.ErrNotFound
	}
	return append([]byte(nil), r.secretCiphertext...), nil
}
func (r *staffMFAApplicationRepositoryStub) CompleteMFAEnrollment(context.Context, [32]byte, domain.StaffID, []byte, int64, [][32]byte, domain.StaffSession) error {
	return nil
}
func (r *staffMFAApplicationRepositoryStub) CompleteMFALogin(context.Context, [32]byte, domain.StaffID, *int64, *[32]byte, domain.StaffSession) error {
	return nil
}
func (r *staffMFAApplicationRepositoryStub) RecordStaffMFAReauthentication(
	_ context.Context,
	staffID domain.StaffID,
	sessionHash [32]byte,
	authVersion, counter int64,
) error {
	r.reauthCalls++
	r.reauthStaffID = staffID
	r.reauthSessionHash = sessionHash
	r.reauthAuthVersion = authVersion
	r.reauthCounter = counter
	if r.reauthErr != nil {
		return r.reauthErr
	}
	if r.counterUsed && counter <= r.lastCounter {
		return domain.ErrNotFound
	}
	r.counterUsed = true
	r.lastCounter = counter
	return nil
}
func (r *staffMFAApplicationRepositoryStub) GetStaffMFAStatus(context.Context, domain.StaffID) (domain.StaffMFAStatus, error) {
	return domain.StaffMFAStatus{}, nil
}
func (r *staffMFAApplicationRepositoryStub) StartStaffMFADeviceRotation(
	_ context.Context,
	staffID domain.StaffID,
	sessionHash [32]byte,
	counter int64,
	ciphertext []byte,
	expiresAt time.Time,
) (int64, error) {
	r.startCalls++
	r.startStaffID = staffID
	r.startSessionHash = sessionHash
	r.startCounter = counter
	r.startCiphertext = append([]byte(nil), ciphertext...)
	r.startExpiresAt = expiresAt
	return 73, r.startErr
}
func (r *staffMFAApplicationRepositoryStub) GetStaffMFADeviceRotation(
	context.Context,
	domain.StaffID,
	int64,
) (domain.StaffMFADeviceRotation, error) {
	r.getRotationCalls++
	if r.getRotationErr != nil {
		return domain.StaffMFADeviceRotation{}, r.getRotationErr
	}
	return r.rotation, nil
}
func (r *staffMFAApplicationRepositoryStub) CompleteStaffMFADeviceRotation(
	_ context.Context,
	staffID domain.StaffID,
	rotationID int64,
	sessionHash [32]byte,
	counter int64,
	hashes [][32]byte,
) error {
	r.completeCalls++
	r.completeStaffID = staffID
	r.completeRotationID = rotationID
	r.completeSessionHash = sessionHash
	r.completeCounter = counter
	r.completeHashes = append([][32]byte(nil), hashes...)
	return r.completeErr
}
func (r *staffMFAApplicationRepositoryStub) CancelStaffMFADeviceRotation(context.Context, domain.StaffID, int64, [32]byte) error {
	return nil
}
func (r *staffMFAApplicationRepositoryStub) RotateStaffMFARecoveryCodes(context.Context, domain.StaffID, int64, [32]byte, [][32]byte) error {
	r.rotateCalls++
	return nil
}

type staffMFAAccountRepositoryStub struct {
	resetCalls int
	reset      domain.StaffMFAReset
	resetErr   error
}

func (*staffMFAAccountRepositoryStub) ListStaffAccounts(context.Context, domain.StaffID) ([]domain.StaffAccount, error) {
	return nil, nil
}
func (*staffMFAAccountRepositoryStub) CreateStaffAccount(context.Context, domain.StaffID, domain.NewStaffAccount) (domain.StaffAccount, error) {
	return domain.StaffAccount{}, nil
}
func (*staffMFAAccountRepositoryStub) SetStaffAccountStatus(context.Context, domain.StaffID, domain.StaffID, domain.AccountStatus) error {
	return nil
}
func (*staffMFAAccountRepositoryStub) ResetStaffPassword(context.Context, domain.StaffID, domain.StaffID, string) error {
	return nil
}
func (r *staffMFAAccountRepositoryStub) ResetStaffMFA(_ context.Context, reset domain.StaffMFAReset) error {
	r.resetCalls++
	r.reset = reset
	return r.resetErr
}

func staffMFAApplicationFixture(
	t *testing.T,
	now time.Time,
	roles []domain.StaffRole,
) (*StaffMFAService, *staffCredentialsRepositoryStub, *staffMFAApplicationRepositoryStub, *staffMFAAccountRepositoryStub, *staffOpaqueTokensStub) {
	t.Helper()

	rawSecret := []byte("12345678901234567890")
	encodedSecret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(rawSecret)
	ciphertext, err := (staffMFACipherStub{}).EncryptSecret([]byte(encodedSecret))
	if err != nil {
		t.Fatalf("encrypt current test TOTP seed: %v", err)
	}

	credentials := &staffCredentialsRepositoryStub{
		credentials: domain.StaffCredentials{
			ID: 19, AuthVersion: 7, DisplayName: "Staff member",
			Email: "staff@example.test", PasswordHash: "test-hash:correct-password",
			Status: domain.AccountStatusActive, MFAEnabled: true,
			Roles: append([]domain.StaffRole(nil), roles...),
		},
	}
	mfa := &staffMFAApplicationRepositoryStub{secretCiphertext: ciphertext}
	accounts := &staffMFAAccountRepositoryStub{}
	tokens := &staffOpaqueTokensStub{}
	service := NewStaffMFAService(
		credentials, mfa, accounts, staffPasswordHasherStub{}, tokens,
		staffMFACipherStub{}, staffMFATestClock{now: now},
	)
	if service == nil {
		t.Fatal("NewStaffMFAService() returned nil")
	}
	return service, credentials, mfa, accounts, tokens
}

func staffMFATestSessionToken(t *testing.T, tokens *staffOpaqueTokensStub) (string, [32]byte) {
	t.Helper()
	token, digest, err := tokens.NewToken()
	if err != nil {
		t.Fatalf("generate test session token: %v", err)
	}
	return token, digest
}

func staffMFATestTOTP(rawSecret []byte, now time.Time) string {
	return staffTOTPCode(rawSecret, now.Unix()/int64(staffMFATOTPPeriod/time.Second))
}

func TestStartDeviceRotationRequiresCurrentPasswordAndTOTP(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	service, _, mfa, _, tokens := staffMFAApplicationFixture(
		t, now, []domain.StaffRole{domain.StaffRoleCurator},
	)
	sessionToken, sessionHash := staffMFATestSessionToken(t, tokens)
	currentSecret := []byte("12345678901234567890")
	currentCode := staffMFATestTOTP(currentSecret, now)

	if _, err := service.StartDeviceRotation(context.Background(), 19, sessionToken, "wrong-password", currentCode); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong current password error = %v, want ErrInvalidCredentials", err)
	}
	wrongCode := "000000"
	if wrongCode == currentCode {
		wrongCode = "999999"
	}
	if _, err := service.StartDeviceRotation(context.Background(), 19, sessionToken, "correct-password", wrongCode); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong current TOTP error = %v, want ErrInvalidCredentials", err)
	}
	if mfa.startCalls != 0 {
		t.Fatalf("invalid reauthentication reached persistence %d times, want 0", mfa.startCalls)
	}

	grant, err := service.StartDeviceRotation(context.Background(), 19, sessionToken, "correct-password", currentCode)
	if err != nil {
		t.Fatalf("valid MFA device rotation start error = %v", err)
	}
	if grant.RotationID != 73 || grant.TOTPSecret == "" || grant.TOTPUri == "" || !grant.ExpiresAt.Equal(now.Add(staffMFADeviceRotationTTL)) {
		t.Fatalf("unexpected device rotation grant: %+v", grant)
	}
	if mfa.startCalls != 1 || mfa.startStaffID != 19 || mfa.startSessionHash != sessionHash ||
		mfa.startCounter != now.Unix()/int64(staffMFATOTPPeriod/time.Second) {
		t.Fatalf("unexpected persistence arguments: %+v", mfa)
	}
	if len(mfa.startCiphertext) == 0 || string(mfa.startCiphertext[:len("encrypted:")]) != "encrypted:" {
		t.Fatal("pending TOTP seed was not encrypted before persistence")
	}
	if string(mfa.startCiphertext) == grant.TOTPSecret {
		t.Fatal("plaintext pending TOTP seed was passed to persistence")
	}
}

func TestCompleteDeviceRotationVerifiesNewTOTPBeforeCommit(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	service, _, mfa, _, tokens := staffMFAApplicationFixture(
		t, now, []domain.StaffRole{domain.StaffRoleCurator},
	)
	sessionToken, sessionHash := staffMFATestSessionToken(t, tokens)
	newRawSecret := []byte("ABCDEFGHIJKLMNOPQRST")
	newSecret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(newRawSecret)
	pendingCiphertext, err := (staffMFACipherStub{}).EncryptSecret([]byte(newSecret))
	if err != nil {
		t.Fatalf("encrypt pending test TOTP seed: %v", err)
	}
	mfa.rotation = domain.StaffMFADeviceRotation{
		ID: 55, StaffID: 19, PendingSecretCiphertext: pendingCiphertext,
		ExpiresAt: now.Add(5 * time.Minute), Attempts: 1,
	}

	wrongCode := "000000"
	if wrongCode == staffMFATestTOTP(newRawSecret, now) {
		wrongCode = "999999"
	}
	if _, err := service.CompleteDeviceRotation(context.Background(), 19, 55, sessionToken, wrongCode); !errors.Is(err, domain.ErrInvalidMFACode) {
		t.Fatalf("wrong new TOTP error = %v, want ErrInvalidMFACode", err)
	}
	if mfa.completeCalls != 0 {
		t.Fatalf("invalid new-device TOTP reached persistence %d times, want 0", mfa.completeCalls)
	}

	codes, err := service.CompleteDeviceRotation(
		context.Background(), 19, 55, sessionToken, staffMFATestTOTP(newRawSecret, now),
	)
	if err != nil {
		t.Fatalf("valid new-device TOTP error = %v", err)
	}
	if len(codes) != staffMFARecoveryCodeCount || mfa.completeCalls != 1 ||
		mfa.completeStaffID != 19 || mfa.completeRotationID != 55 ||
		mfa.completeSessionHash != sessionHash ||
		mfa.completeCounter != now.Unix()/int64(staffMFATOTPPeriod/time.Second) ||
		len(mfa.completeHashes) != staffMFARecoveryCodeCount {
		t.Fatalf("unexpected completed rotation persistence state: calls=%d id=%d rotation=%d counter=%d hashes=%d",
			mfa.completeCalls, mfa.completeStaffID, mfa.completeRotationID, mfa.completeCounter, len(mfa.completeHashes))
	}
	for i, code := range codes {
		normalized := strings.ToUpper(strings.ReplaceAll(code, "-", ""))
		if len(normalized) != 16 {
			t.Fatalf("recovery code %d has invalid length: %q", i, code)
		}
	}
}

func TestResetStaffMFARequiresAdministratorAndFreshPasswordTOTP(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	service, _, mfa, accounts, tokens := staffMFAApplicationFixture(
		t, now, []domain.StaffRole{domain.StaffRoleAdministrator},
	)
	sessionToken, sessionHash := staffMFATestSessionToken(t, tokens)
	currentSecret := []byte("12345678901234567890")
	currentCode := staffMFATestTOTP(currentSecret, now)

	if err := service.ResetStaffMFA(
		context.Background(), 19, 20, sessionToken, "wrong-password", currentCode,
		"target@example.test", "lost authenticator device",
	); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong current password error = %v, want ErrInvalidCredentials", err)
	}
	if err := service.ResetStaffMFA(
		context.Background(), 19, 20, sessionToken, "correct-password", "000000",
		"target@example.test", "lost authenticator device",
	); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong current TOTP error = %v, want ErrInvalidCredentials", err)
	}
	if mfa.reauthCalls != 0 || accounts.resetCalls != 0 {
		t.Fatalf("invalid reauthentication reached persistence: reauth=%d reset=%d", mfa.reauthCalls, accounts.resetCalls)
	}

	if err := service.ResetStaffMFA(
		context.Background(), 19, 20, sessionToken, "correct-password", currentCode,
		" TARGET@EXAMPLE.TEST ", " lost authenticator device ",
	); err != nil {
		t.Fatalf("valid administrative MFA reset error = %v", err)
	}
	if mfa.reauthCalls != 1 || accounts.resetCalls != 1 ||
		mfa.reauthStaffID != 19 || mfa.reauthSessionHash != sessionHash ||
		mfa.reauthAuthVersion != 7 || mfa.reauthCounter != now.Unix()/int64(staffMFATOTPPeriod/time.Second) {
		t.Fatalf("unexpected fresh reauthentication persistence: %+v", mfa)
	}
	if accounts.reset.ActorID != 19 || accounts.reset.TargetID != 20 ||
		accounts.reset.ActorSessionTokenHash != sessionHash ||
		accounts.reset.ExpectedActorAuthVersion != 7 ||
		accounts.reset.ConfirmationEmail != "target@example.test" ||
		accounts.reset.Reason != "lost authenticator device" {
		t.Fatalf("unexpected administrative reset command: %+v", accounts.reset)
	}

	if err := service.ResetStaffMFA(
		context.Background(), 19, 20, sessionToken, "correct-password", currentCode,
		"target@example.test", "lost authenticator device",
	); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("reused current TOTP counter error = %v, want ErrInvalidCredentials", err)
	}
	if accounts.resetCalls != 1 {
		t.Fatalf("reused TOTP counter reached account reset %d times, want 1", accounts.resetCalls)
	}
}

func TestResetStaffMFADeniesCuratorEvenWithValidFactors(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	service, _, mfa, accounts, tokens := staffMFAApplicationFixture(
		t, now, []domain.StaffRole{domain.StaffRoleCurator},
	)
	sessionToken, _ := staffMFATestSessionToken(t, tokens)
	currentCode := staffMFATestTOTP([]byte("12345678901234567890"), now)

	if err := service.ResetStaffMFA(
		context.Background(), 19, 20, sessionToken, "correct-password", currentCode,
		"target@example.test", "lost authenticator device",
	); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("curator reset error = %v, want ErrInvalidState", err)
	}
	if mfa.reauthCalls != 0 || accounts.resetCalls != 0 {
		t.Fatalf("curator reset reached persistence: reauth=%d reset=%d", mfa.reauthCalls, accounts.resetCalls)
	}
}

