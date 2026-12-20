package service

import (
	"bytes"
	"context"
	"encoding/base32"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestStaffTOTPMatchesRFC6238SixDigitVector(t *testing.T) {
	secret := []byte("12345678901234567890")
	if got := staffTOTPCode(secret, 1); got != "287082" {
		t.Fatalf("staffTOTPCode(counter=1) = %q, want 287082", got)
	}
	now := time.Unix(59, 0)
	counter, valid := verifyStaffTOTP(secret, "287082", now)
	if !valid || counter != 1 {
		t.Fatalf("verifyStaffTOTP() = (%d, %v), want (1, true)", counter, valid)
	}
	if _, valid := verifyStaffTOTP(secret, "287083", now); valid {
		t.Fatal("verifyStaffTOTP() accepted an incorrect code")
	}
}

func TestStaffTOTPUsesCurrentCounterWhenAdjacentCodesMatch(t *testing.T) {
	secret := []byte("Quantum103-adjacent-TOTP-regression")
	previousCounter := int64(13362)
	currentCounter := previousCounter + 1
	previousCode := staffTOTPCode(secret, previousCounter)
	currentCode := staffTOTPCode(secret, currentCounter)
	if previousCode != currentCode {
		t.Fatalf("regression fixture codes differ: previous=%q current=%q", previousCode, currentCode)
	}

	now := time.Unix(currentCounter*int64(staffMFATOTPPeriod/time.Second), 0)
	gotCounter, valid := verifyStaffTOTP(secret, currentCode, now)
	if !valid || gotCounter != currentCounter {
		t.Fatalf("verifyStaffTOTP() = (%d, %v), want current counter (%d, true) when adjacent codes match",
			gotCounter, valid, currentCounter)
	}
}

func TestStaffTOTPAcceptsCurrentAndPreviousIntervalsOnly(t *testing.T) {
	secret := []byte("12345678901234567890")
	tests := []struct {
		name        string
		now         time.Time
		codeCounter int64
		wantCounter int64
		wantValid   bool
	}{
		{
			name:        "current interval",
			now:         time.Unix(60, 0),
			codeCounter: 2,
			wantCounter: 2,
			wantValid:   true,
		},
		{
			name:        "previous interval",
			now:         time.Unix(60, 0),
			codeCounter: 1,
			wantCounter: 1,
			wantValid:   true,
		},
		{
			name:        "too old interval",
			now:         time.Unix(60, 0),
			codeCounter: 0,
			wantValid:   false,
		},
		{
			name:        "future interval",
			now:         time.Unix(60, 0),
			codeCounter: 3,
			wantValid:   false,
		},
		{
			name:        "current code immediately before boundary",
			now:         time.Unix(29, 999999999),
			codeCounter: 0,
			wantCounter: 0,
			wantValid:   true,
		},
		{
			name:        "previous code exactly at boundary",
			now:         time.Unix(30, 0),
			codeCounter: 0,
			wantCounter: 0,
			wantValid:   true,
		},
		{
			name:        "previous code immediately after boundary",
			now:         time.Unix(30, 1),
			codeCounter: 0,
			wantCounter: 0,
			wantValid:   true,
		},
		{
			name:        "previous code immediately before next boundary",
			now:         time.Unix(89, 999999999),
			codeCounter: 1,
			wantCounter: 1,
			wantValid:   true,
		},
		{
			name:        "code becomes too old at the next boundary",
			now:         time.Unix(90, 0),
			codeCounter: 1,
			wantValid:   false,
		},
		{
			name:        "new previous code is accepted at the next boundary",
			now:         time.Unix(90, 0),
			codeCounter: 2,
			wantCounter: 2,
			wantValid:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code := staffTOTPCode(secret, tt.codeCounter)
			gotCounter, valid := verifyStaffTOTP(secret, code, tt.now)
			if valid != tt.wantValid {
				t.Fatalf("verifyStaffTOTP(counter=%d, now=%s) valid=%v, want %v",
					tt.codeCounter, tt.now.Format(time.RFC3339Nano), valid, tt.wantValid)
			}
			if valid && gotCounter != tt.wantCounter {
				t.Fatalf("verifyStaffTOTP() counter=%d, want %d", gotCounter, tt.wantCounter)
			}
		})
	}
}

func TestStaffTOTPUriKeepsGoogleAuthenticatorCompatibleDefaults(t *testing.T) {
	if staffMFATOTPPeriod != 30*time.Second {
		t.Fatalf("TOTP period = %s, want 30s", staffMFATOTPPeriod)
	}

	uri := staffTOTPUri("admin@example.test", "JBSWY3DPEHPK3PXP")
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("parse TOTP URI: %v", err)
	}
	query := parsed.Query()
	if parsed.Scheme != "otpauth" || parsed.Host != "totp" {
		t.Fatalf("TOTP URI scheme/host = %q/%q, want otpauth/totp", parsed.Scheme, parsed.Host)
	}
	if query.Get("secret") != "JBSWY3DPEHPK3PXP" ||
		query.Get("issuer") != "Слово" ||
		query.Get("algorithm") != "SHA1" ||
		query.Get("digits") != "6" ||
		query.Get("period") != "30" {
		t.Fatalf("unexpected TOTP URI parameters: %v", query)
	}
}

func TestStaffMFASecretEncryptionRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	secret, err := newStaffTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := encryptStaffMFASecret(key, secret)
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := decryptStaffMFASecret(key, ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plaintext, decoded) {
		t.Fatal("decrypted secret does not match original secret")
	}
	if _, err := decryptStaffMFASecret(bytes.Repeat([]byte{0x24}, 32), ciphertext); err == nil {
		t.Fatal("decryption with the wrong key unexpectedly succeeded")
	}
}

func TestStaffMFARecoveryCodesAreRandomAndHashable(t *testing.T) {
	codes, hashes, err := newStaffMFARecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != staffMFARecoveryCodeCount || len(hashes) != len(codes) {
		t.Fatalf("generated %d codes and %d hashes", len(codes), len(hashes))
	}
	seen := make(map[[32]byte]bool)
	for _, hash := range hashes {
		if seen[hash] {
			t.Fatal("duplicate recovery code generated")
		}
		seen[hash] = true
	}
	for i, code := range codes {
		hash, valid := hashStaffMFARecoveryCode(code)
		if !valid || hash != hashes[i] {
			t.Fatalf("recovery code %q did not round-trip to its hash", code)
		}
	}
}

func TestNewStaffMFASessionCarriesOnlyNonSecretDeviceMetadata(t *testing.T) {
	now := time.Date(2026, 12, 12, 17, 0, 0, 0, time.UTC)
	sessionToken, csrfToken, session, err := newStaffMFASession(
		41, now, "Test Browser / Test OS", "203.0.113.17",
	)
	if err != nil {
		t.Fatalf("newStaffMFASession: %v", err)
	}
	if session.StaffID != 41 || session.UserAgent != "Test Browser / Test OS" ||
		session.IPAddress != "203.0.113.17" {
		t.Fatalf("session device metadata = %+v", session)
	}
	if session.TokenHash != auth.HashToken(sessionToken) ||
		session.CSRFTokenHash != auth.HashToken(csrfToken) {
		t.Fatal("session did not retain only the expected token digests")
	}
	if session.ExpiresAt.Sub(now) != staffSessionTTL {
		t.Fatalf("session expiry = %s, want TTL %s", session.ExpiresAt, staffSessionTTL)
	}
	if bytes.Contains(session.TokenHash[:], []byte(sessionToken)) ||
		bytes.Contains(session.CSRFTokenHash[:], []byte(csrfToken)) {
		t.Fatal("session token or CSRF token was stored as raw bytes")
	}
}


func TestStaffTrustedDeviceTokenIsBoundToBrowserAndExpiresAfterThreeDays(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc := &StaffAuthService{
		now:              func() time.Time { return now },
		mfaEncryptionKey: bytes.Repeat([]byte{0x5a}, 32),
	}
	token, expiresAt, err := svc.issueTrustedDeviceToken(42, 7, "Example Browser/1.0")
	if err != nil {
		t.Fatalf("issue trusted-device token: %v", err)
	}
	if token == "" || expiresAt.Sub(now) != staffTrustedDeviceTTL {
		t.Fatalf("token/expiry = (%q, %s), want token and %s", token, expiresAt, staffTrustedDeviceTTL)
	}
	if !svc.validTrustedDeviceToken(token, 42, 7, "Example Browser/1.0") {
		t.Fatal("valid token was rejected for the issuing account and browser")
	}
	if svc.validTrustedDeviceToken(token, 43, 7, "Example Browser/1.0") {
		t.Fatal("token was accepted for another staff account")
	}
	if svc.validTrustedDeviceToken(token, 42, 8, "Example Browser/1.0") {
		t.Fatal("token was accepted after auth_version changed")
	}
	if svc.validTrustedDeviceToken(token, 42, 7, "Different Browser/1.0") {
		t.Fatal("token was accepted for a different browser")
	}
	now = expiresAt
	if svc.validTrustedDeviceToken(token, 42, 7, "Example Browser/1.0") {
		t.Fatal("token was accepted at or after its expiry")
	}
}

func TestTrustedDeviceLoginRequiresPasswordAndCreatesMFAAuthenticatedSession(t *testing.T) {
	const password = "correct horse battery staple"
	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	store := &fakeStaffAuthStore{credentials: domain.StaffCredentials{
		ID: 42, AuthVersion: 7, DisplayName: "Admin", Email: "admin@example.test",
		PasswordHash: passwordHash, AccountStatus: "active", MFAEnabled: true,
		Roles: []string{"administrator"},
	}}
	svc := NewStaffAuthService(store)
	svc.mfaEncryptionKey = bytes.Repeat([]byte{0x5a}, 32)
	token, expiresAt, err := svc.issueTrustedDeviceToken(42, 7, "Example Browser/1.0")
	if err != nil {
		t.Fatalf("issue trusted-device token: %v", err)
	}

	result, err := svc.LoginWithTrustedDevice(
		context.Background(), "admin@example.test", password, token,
		"Example Browser/1.0", "203.0.113.17",
	)
	if err != nil {
		t.Fatalf("trusted-device login: %v", err)
	}
	if result.MFARequired || result.SessionToken == "" || result.CSRFToken == "" ||
		result.StaffID != 42 || !result.ExpiresAt.After(time.Now()) {
		t.Fatalf("unexpected trusted-device login result: %+v", result)
	}
	if !store.created || store.session.AuthVersion != 7 ||
		store.session.UserAgent != "Example Browser/1.0" || store.session.IPAddress != "203.0.113.17" {
		t.Fatalf("created session does not match the password-checked account/device: %+v", store.session)
	}
	if result.TrustedDeviceToken != "" || !expiresAt.After(time.Now()) {
		t.Fatal("password-only login must preserve the original fixed trust expiry instead of extending it")
	}

	wrongPasswordStore := &fakeStaffAuthStore{credentials: store.credentials}
	wrongPasswordService := NewStaffAuthService(wrongPasswordStore)
	wrongPasswordService.mfaEncryptionKey = bytes.Repeat([]byte{0x5a}, 32)
	if _, err := wrongPasswordService.LoginWithTrustedDevice(
		context.Background(), "admin@example.test", "wrong password", token,
		"Example Browser/1.0", "203.0.113.17",
	); !errors.Is(err, ErrInvalidStaffCredentials) {
		t.Fatalf("wrong password with a valid device token returned %v, want invalid credentials", err)
	}
	if wrongPasswordStore.created {
		t.Fatal("trusted-device token bypassed the account password")
	}
}
