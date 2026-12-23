package repository

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestCompleteMFALoginRejectsReusedTOTPCounter(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-mfa-replay-test-%d-", time.Now().UnixNano())

	var staffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (
			display_name, email, password_hash, account_status, mfa_enabled, mfa_secret_ciphertext
		)
		VALUES ($1, $2, 'test-password-hash', 'active', TRUE, $3)
		RETURNING id
	`, "MFA replay test", prefix+"@example.test", make([]byte, 48)).Scan(&staffID); err != nil {
		t.Fatalf("create MFA-enabled staff account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID); err != nil {
			t.Errorf("cleanup MFA replay test staff account: %v", err)
		}
	})

	var authVersion int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", staffID).Scan(&authVersion); err != nil {
		t.Fatalf("read MFA replay test auth version: %v", err)
	}

	challengeHashes := [2][32]byte{
		sha256.Sum256([]byte(prefix + "challenge-1")),
		sha256.Sum256([]byte(prefix + "challenge-2")),
	}
	for i, challengeHash := range challengeHashes {
		if _, err := pool.Exec(ctx, `
			INSERT INTO staff_mfa_challenges (token_hash, staff_id, auth_version, challenge_type, expires_at)
			VALUES ($1, $2, $3, 'login', now() + INTERVAL '1 minute')
		`, challengeHash[:], staffID, authVersion); err != nil {
			t.Fatalf("create login challenge %d: %v", i+1, err)
		}
	}

	counter := time.Now().Unix() / 30
	newSession := func(label string) domain.StaffSession {
		return domain.StaffSession{
			StaffID:       staffID,
			AuthVersion:   authVersion,
			TokenHash:     sha256.Sum256([]byte(prefix + label + "-session")),
			CSRFTokenHash: sha256.Sum256([]byte(prefix + label + "-csrf")),
			ExpiresAt:     time.Now().Add(time.Hour),
			UserAgent:     "MFA integration browser",
			IPAddress:     "203.0.113.61",
		}
	}

	firstSession := newSession("first")
	if err := repo.CompleteMFALogin(ctx, challengeHashes[0], staffID, &counter, nil, firstSession); err != nil {
		t.Fatalf("first use of TOTP counter %d should succeed: %v", counter, err)
	}

	replaySession := newSession("replay")
	err := repo.CompleteMFALogin(ctx, challengeHashes[1], staffID, &counter, nil, replaySession)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("reusing TOTP counter %d returned %v, want ErrNotFound", counter, err)
	}

	var storedCounter int64
	if err := pool.QueryRow(ctx, "SELECT mfa_last_counter FROM staff_accounts WHERE id = $1", staffID).Scan(&storedCounter); err != nil {
		t.Fatalf("read stored TOTP counter: %v", err)
	}
	if storedCounter != counter {
		t.Fatalf("stored TOTP counter = %d, want %d", storedCounter, counter)
	}

	var sessionCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1", staffID).Scan(&sessionCount); err != nil {
		t.Fatalf("count MFA sessions: %v", err)
	}
	if sessionCount != 1 {
		t.Fatalf("created %d sessions after first use and replay, want exactly 1", sessionCount)
	}
}

func TestCompleteMFALoginConsumesChallengeExactlyOnce(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-mfa-challenge-replay-%d-", time.Now().UnixNano())
	var staffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (
			display_name, email, password_hash, account_status, mfa_enabled, mfa_secret_ciphertext
		)
		VALUES ($1, $2, 'test-password-hash', 'active', TRUE, $3)
		RETURNING id
	`, "MFA challenge replay test", prefix+"@example.test", make([]byte, 48)).Scan(&staffID); err != nil {
		t.Fatalf("create MFA-enabled test account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID); err != nil {
			t.Errorf("cleanup MFA challenge replay account: %v", err)
		}
	})

	var authVersion int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", staffID).Scan(&authVersion); err != nil {
		t.Fatalf("read MFA challenge replay auth version: %v", err)
	}

	challengeHash := sha256.Sum256([]byte(prefix + "single-use-challenge"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges (token_hash, staff_id, auth_version, challenge_type, expires_at)
		VALUES ($1, $2, $3, 'login', now() + INTERVAL '1 minute')
	`, challengeHash[:], staffID, authVersion); err != nil {
		t.Fatalf("create one-time login challenge: %v", err)
	}
	makeSession := func(label string) domain.StaffSession {
		return domain.StaffSession{
			StaffID:       staffID,
			AuthVersion:   authVersion,
			TokenHash:     sha256.Sum256([]byte(prefix + label + "-session")),
			CSRFTokenHash: sha256.Sum256([]byte(prefix + label + "-csrf")),
			ExpiresAt:     time.Now().Add(time.Hour),
			UserAgent:     "MFA integration browser",
			IPAddress:     "203.0.113.61",
		}
	}
	counter := time.Now().Unix() / 30
	if err := repo.CompleteMFALogin(ctx, challengeHash, staffID, &counter, nil, makeSession("first")); err != nil {
		t.Fatalf("first challenge use should succeed: %v", err)
	}
	var savedUserAgent, savedIPAddress string
	firstSessionHash := sha256.Sum256([]byte(prefix + "first-session"))
	if err := pool.QueryRow(ctx, `
		SELECT user_agent, host(ip_address) FROM staff_sessions WHERE staff_id = $1 AND token_hash = $2
	`, staffID, firstSessionHash[:]).Scan(&savedUserAgent, &savedIPAddress); err != nil {
		t.Fatalf("read MFA session device metadata: %v", err)
	}
	if savedUserAgent != "MFA integration browser" || savedIPAddress != "203.0.113.61" {
		t.Fatalf("persisted MFA session device metadata = %q/%q", savedUserAgent, savedIPAddress)
	}
	nextCounter := counter + 1
	err := repo.CompleteMFALogin(ctx, challengeHash, staffID, &nextCounter, nil, makeSession("replay"))
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("second use of the same challenge returned %v, want ErrNotFound", err)
	}
	var sessions int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1", staffID).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 1 {
		t.Fatalf("challenge replay created %d sessions, want exactly one", sessions)
	}
}

func TestGetMFAChallengeStaffIDDoesNotConsumeVerificationAttempt(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-mfa-identity-lookup-%d-", time.Now().UnixNano())
	var staffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status, mfa_enabled, mfa_secret_ciphertext)
		VALUES ($1, $2, 'active', TRUE, $3)
		RETURNING id
	`, "MFA identity lookup test", prefix+"@example.test", make([]byte, 48)).Scan(&staffID); err != nil {
		t.Fatalf("create MFA-enabled test account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID); err != nil {
			t.Errorf("cleanup MFA identity lookup account: %v", err)
		}
	})

	challengeHash := sha256.Sum256([]byte(prefix + "challenge"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges (token_hash, staff_id, challenge_type, expires_at)
		VALUES ($1, $2, 'login', now() + INTERVAL '1 minute')
	`, challengeHash[:], staffID); err != nil {
		t.Fatalf("create one-time login challenge: %v", err)
	}

	gotStaffID, err := repo.GetMFAChallengeStaffID(ctx, challengeHash)
	if err != nil || gotStaffID != staffID {
		t.Fatalf("read-only challenge identity = (%d, %v), want (%d, nil)", gotStaffID, err, staffID)
	}
	var attempts int
	if err := pool.QueryRow(ctx, "SELECT attempts FROM staff_mfa_challenges WHERE token_hash = $1", challengeHash[:]).Scan(&attempts); err != nil {
		t.Fatalf("read attempts after identity lookup: %v", err)
	}
	if attempts != 0 {
		t.Fatalf("identity lookup consumed %d MFA verification attempts, want 0", attempts)
	}

	if _, err := repo.GetMFAChallenge(ctx, challengeHash); err != nil {
		t.Fatalf("normal challenge verification lookup should succeed: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT attempts FROM staff_mfa_challenges WHERE token_hash = $1", challengeHash[:]).Scan(&attempts); err != nil {
		t.Fatalf("read attempts after verification lookup: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("normal verification lookup attempts = %d, want 1", attempts)
	}

	// Exhaust this challenge's local five-attempt allowance. The limiter's
	// read-only owner lookup must still resolve the account until expiry, so
	// obtaining a fresh challenge cannot reset the account-global MFA bucket.
	for attempt := 1; attempt < 5; attempt++ {
		if _, err := repo.GetMFAChallenge(ctx, challengeHash); err != nil {
			t.Fatalf("challenge verification lookup %d should still be allowed: %v", attempt+1, err)
		}
	}
	gotStaffID, err = repo.GetMFAChallengeStaffID(ctx, challengeHash)
	if err != nil || gotStaffID != staffID {
		t.Fatalf("exhausted challenge identity = (%d, %v), want (%d, nil)", gotStaffID, err, staffID)
	}
	if err := pool.QueryRow(ctx, "SELECT attempts FROM staff_mfa_challenges WHERE token_hash = $1", challengeHash[:]).Scan(&attempts); err != nil {
		t.Fatalf("read attempts after exhausted-challenge identity lookup: %v", err)
	}
	if attempts != 5 {
		t.Fatalf("read-only identity lookup changed exhausted challenge attempts to %d, want 5", attempts)
	}
	if _, err := repo.GetMFAChallenge(ctx, challengeHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sixth verification lookup error = %v, want ErrNotFound", err)
	}
}

func TestGetMFAChallengeRejectsExpiredChallenge(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-mfa-expired-challenge-%d-", time.Now().UnixNano())
	var staffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status, mfa_enabled, mfa_secret_ciphertext)
		VALUES ('Expired MFA challenge', $1, 'active', TRUE, $2)
		RETURNING id
	`, prefix+"@example.test", make([]byte, 48)).Scan(&staffID); err != nil {
		t.Fatalf("create MFA-enabled test account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID); err != nil {
			t.Errorf("cleanup expired challenge account: %v", err)
		}
	})
	challengeHash := sha256.Sum256([]byte(prefix + "expired-challenge"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges (token_hash, staff_id, challenge_type, created_at, expires_at)
		VALUES ($1, $2, 'login', now() - INTERVAL '2 seconds', now() - INTERVAL '1 second')
	`, challengeHash[:], staffID); err != nil {
		t.Fatalf("create expired challenge: %v", err)
	}
	if _, err := repo.GetMFAChallenge(ctx, challengeHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired challenge lookup error = %v, want ErrNotFound", err)
	}
	var sessions int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1", staffID).Scan(&sessions); err != nil {
		t.Fatalf("count sessions after expired challenge: %v", err)
	}
	if sessions != 0 {
		t.Fatalf("expired challenge created %d session(s), want 0", sessions)
	}
}

func TestGetMFAChallengeEnforcesFiveAttemptLimit(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-mfa-attempt-limit-%d-", time.Now().UnixNano())
	var staffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status, mfa_enabled, mfa_secret_ciphertext)
		VALUES ('MFA attempt limit', $1, 'active', TRUE, $2)
		RETURNING id
	`, prefix+"@example.test", make([]byte, 48)).Scan(&staffID); err != nil {
		t.Fatalf("create MFA-enabled test account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID); err != nil {
			t.Errorf("cleanup MFA attempt-limit account: %v", err)
		}
	})

	challengeHash := sha256.Sum256([]byte(prefix + "single-use-challenge"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges (token_hash, staff_id, challenge_type, expires_at)
		VALUES ($1, $2, 'login', now() + INTERVAL '1 minute')
	`, challengeHash[:], staffID); err != nil {
		t.Fatalf("create limited MFA challenge: %v", err)
	}

	for attempt := 1; attempt <= 5; attempt++ {
		challenge, err := repo.GetMFAChallenge(ctx, challengeHash)
		if err != nil || challenge.StaffID != staffID {
			t.Fatalf("MFA challenge attempt %d = (%+v, %v), want a valid challenge", attempt, challenge, err)
		}
	}
	if _, err := repo.GetMFAChallenge(ctx, challengeHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sixth MFA challenge lookup error = %v, want ErrNotFound", err)
	}

	var attempts int
	if err := pool.QueryRow(ctx, "SELECT attempts FROM staff_mfa_challenges WHERE token_hash = $1", challengeHash[:]).Scan(&attempts); err != nil {
		t.Fatalf("read MFA challenge attempt count: %v", err)
	}
	if attempts != 5 {
		t.Fatalf("stored MFA challenge attempts = %d, want exactly 5", attempts)
	}
	var sessionCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1", staffID).Scan(&sessionCount); err != nil {
		t.Fatalf("count sessions after exhausted challenge: %v", err)
	}
	if sessionCount != 0 {
		t.Fatalf("exhausted challenge produced %d sessions, want 0", sessionCount)
	}
}
