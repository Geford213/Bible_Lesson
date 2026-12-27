package service

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type recoveryFirstMFAStore struct {
	*fakeStaffAuthStore
	challengeHash     [32]byte
	challenge         domain.StaffMFAChallenge
	credentials       domain.StaffCredentials
	expectedRecovery  [32]byte
	secretReadCalls   int
	challengeReads    int
	identityReads     int
	identityErr       error
	completedRecovery *[32]byte
	createdSession    domain.StaffSession
}

func (s *recoveryFirstMFAStore) GetCredentialsByID(_ context.Context, staffID int64) (domain.StaffCredentials, error) {
	if staffID != s.credentials.ID {
		return domain.StaffCredentials{}, domain.ErrNotFound
	}
	return s.credentials, nil
}

func (s *recoveryFirstMFAStore) UpdatePasswordAndRevokeSessions(context.Context, int64, string) error {
	return nil
}

func (s *recoveryFirstMFAStore) CreateMFAChallenge(context.Context, [32]byte, domain.StaffMFAChallenge) error {
	return nil
}

func (s *recoveryFirstMFAStore) GetMFAChallenge(_ context.Context, hash [32]byte) (domain.StaffMFAChallenge, error) {
	s.challengeReads++
	if hash != s.challengeHash {
		return domain.StaffMFAChallenge{}, domain.ErrNotFound
	}
	return s.challenge, nil
}

func (s *recoveryFirstMFAStore) GetMFAChallengeStaffID(_ context.Context, hash [32]byte) (int64, error) {
	s.identityReads++
	if s.identityErr != nil {
		return 0, s.identityErr
	}
	if hash != s.challengeHash {
		return 0, domain.ErrNotFound
	}
	return s.challenge.StaffID, nil
}

func (s *recoveryFirstMFAStore) GetMFASecretCiphertext(context.Context, int64) ([]byte, error) {
	s.secretReadCalls++
	return bytes.Repeat([]byte{0x7f}, 48), nil
}

func (s *recoveryFirstMFAStore) CompleteMFAEnrollment(context.Context, [32]byte, int64, []byte, int64, [][32]byte, domain.StaffSession) error {
	return domain.ErrInvalidState
}

func (s *recoveryFirstMFAStore) CompleteMFALogin(
	_ context.Context,
	challengeHash [32]byte,
	staffID int64,
	counter *int64,
	recoveryHash *[32]byte,
	session domain.StaffSession,
) error {
	if challengeHash != s.challengeHash || staffID != s.credentials.ID ||
		counter != nil || recoveryHash == nil || *recoveryHash != s.expectedRecovery {
		return domain.ErrNotFound
	}
	s.completedRecovery = recoveryHash
	s.createdSession = session
	return nil
}

func TestMFAChallengeEmailLookupDoesNotConsumeVerificationAttempt(t *testing.T) {
	challengeToken, _, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	store := &recoveryFirstMFAStore{
		fakeStaffAuthStore: &fakeStaffAuthStore{},
		challengeHash:      auth.HashToken(challengeToken),
		challenge: domain.StaffMFAChallenge{
			StaffID: 17, AuthVersion: 1, Type: "login", ExpiresAt: now.Add(time.Minute),
		},
		credentials: domain.StaffCredentials{
			ID: 17, AuthVersion: 1, Email: "staff@example.test", AccountStatus: "active", MFAEnabled: true,
		},
	}
	service, err := NewStaffAuthServiceWithMFA(store, bytes.Repeat([]byte{0x24}, 32))
	if err != nil {
		t.Fatalf("create MFA service: %v", err)
	}
	service.now = func() time.Time { return now }

	email, err := service.MFAChallengeEmail(context.Background(), challengeToken)
	if err != nil {
		t.Fatalf("resolve MFA challenge email: %v", err)
	}
	if email != "staff@example.test" {
		t.Fatalf("challenge email = %q, want staff@example.test", email)
	}
	if store.identityReads != 1 || store.challengeReads != 0 {
		t.Fatalf("identity lookup/challenge verification reads = %d/%d, want 1/0",
			store.identityReads, store.challengeReads)
	}
}

func TestVerifyMFARecoveryCodeDoesNotDependOnTOTPEncryptionKey(t *testing.T) {
	const code = "ABCDEFGH234567XY"
	recoveryHash, valid := hashStaffMFARecoveryCode(code)
	if !valid {
		t.Fatal("test recovery code is not valid")
	}
	challengeToken, _, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	challengeHash := auth.HashToken(challengeToken)
	store := &recoveryFirstMFAStore{
		fakeStaffAuthStore: &fakeStaffAuthStore{},
		challengeHash:      challengeHash,
		challenge: domain.StaffMFAChallenge{
			StaffID: 17, AuthVersion: 1, Type: "login", ExpiresAt: now.Add(time.Minute),
		},
		credentials: domain.StaffCredentials{
			ID: 17, AuthVersion: 1, Email: "staff@example.test", AccountStatus: "active", MFAEnabled: true,
		},
		expectedRecovery: recoveryHash,
	}
	service, err := NewStaffAuthServiceWithMFA(store, bytes.Repeat([]byte{0x24}, 32))
	if err != nil {
		t.Fatalf("create MFA service: %v", err)
	}
	service.now = func() time.Time { return now }
	result, err := service.VerifyMFA(context.Background(), challengeToken, code)
	if err != nil {
		t.Fatalf("valid recovery code should authenticate without decrypting the seed: %v", err)
	}
	if store.secretReadCalls != 0 {
		t.Fatalf("TOTP ciphertext read %d times before recovery authentication; want 0", store.secretReadCalls)
	}
	if store.completedRecovery == nil || *store.completedRecovery != recoveryHash {
		t.Fatal("recovery code was not passed to atomic repository consumption")
	}
	if store.createdSession.StaffID != 17 || result.SessionToken == "" || result.CSRFToken == "" {
		t.Fatalf("recovery login did not create an authenticated session: result=%+v", result)
	}
}

func TestMFAChallengeEmailPropagatesIdentityStoreFailures(t *testing.T) {
	challengeToken, _, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	storageErr := errors.New("temporary database failure")
	store := &recoveryFirstMFAStore{
		fakeStaffAuthStore: &fakeStaffAuthStore{},
		challengeHash:      auth.HashToken(challengeToken),
		identityErr:        storageErr,
	}
	service, err := NewStaffAuthServiceWithMFA(store, bytes.Repeat([]byte{0x24}, 32))
	if err != nil {
		t.Fatalf("create MFA service: %v", err)
	}

	_, err = service.MFAChallengeEmail(context.Background(), challengeToken)
	if !errors.Is(err, storageErr) {
		t.Fatalf("MFAChallengeEmail error = %v, want underlying storage error", err)
	}
	if errors.Is(err, ErrInvalidMFACode) {
		t.Fatal("storage failure was converted into an invalid challenge; caller must fail closed")
	}
}

func TestVerifyMFARejectsChallengeFromPreviousAuthVersion(t *testing.T) {
	const code = "ABCDEFGH234567XY"
	recoveryHash, valid := hashStaffMFARecoveryCode(code)
	if !valid {
		t.Fatal("test recovery code is not valid")
	}
	challengeToken, _, err := auth.NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	store := &recoveryFirstMFAStore{
		fakeStaffAuthStore: &fakeStaffAuthStore{},
		challengeHash:      auth.HashToken(challengeToken),
		challenge: domain.StaffMFAChallenge{
			StaffID: 17, AuthVersion: 4, Type: "login", ExpiresAt: now.Add(time.Minute),
		},
		credentials: domain.StaffCredentials{
			ID: 17, AuthVersion: 5, Email: "staff@example.test", AccountStatus: "active", MFAEnabled: true,
		},
		expectedRecovery: recoveryHash,
	}
	mfaService, err := NewStaffAuthServiceWithMFA(store, bytes.Repeat([]byte{0x24}, 32))
	if err != nil {
		t.Fatalf("create MFA service: %v", err)
	}
	mfaService.now = func() time.Time { return now }
	if _, err := mfaService.VerifyMFA(context.Background(), challengeToken, code); !errors.Is(err, ErrInvalidMFACode) {
		t.Fatalf("stale MFA challenge error = %v, want ErrInvalidMFACode", err)
	}
	if store.completedRecovery != nil || store.secretReadCalls != 0 {
		t.Fatal("stale MFA challenge reached factor consumption or secret lookup")
	}
}
