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

func TestGetActiveSessionByTokenHash(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-session-test-%d-", time.Now().UnixNano())

	insertStaff := func(status, suffix string) int64 {
		t.Helper()
		var id int64
		mfaEnabled := status == "active"
		var secret any
		if mfaEnabled {
			secret = make([]byte, 48)
		}
		err := pool.QueryRow(ctx, `
			INSERT INTO staff_accounts (display_name, email, account_status, mfa_enabled, mfa_secret_ciphertext)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id
		`, "Session test "+suffix, prefix+suffix+"@example.test", status, mfaEnabled, secret).Scan(&id)
		if err != nil {
			t.Fatalf("create %s staff account: %v", suffix, err)
		}
		return id
	}

	activeStaffID := insertStaff("active", "active")
	inactiveStaffID := insertStaff("inactive", "inactive")
	var administratorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&administratorRoleID); err != nil {
		t.Fatalf("read administrator role ID: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id) VALUES ($1, $2, $1)", activeStaffID, administratorRoleID); err != nil {
		t.Fatalf("assign administrator role: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id IN ($1, $2)", activeStaffID, inactiveStaffID); err != nil {
			t.Errorf("cleanup staff role assignments: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id IN ($1, $2)", activeStaffID, inactiveStaffID); err != nil {
			t.Errorf("cleanup staff auth integration data: %v", err)
		}
	})

	now := time.Now()
	validExpiry := now.Add(time.Hour)
	validTokenHash := sha256.Sum256([]byte(prefix + "valid-token"))
	validCSRFHash := sha256.Sum256([]byte(prefix + "csrf-token"))

	insertSession := func(staffID int64, tokenHash, csrfHash [32]byte, expiresAt time.Time, revokedAt *time.Time) {
		t.Helper()
		_, err := pool.Exec(ctx, `
			INSERT INTO staff_sessions (staff_id, token_hash, csrf_token_hash, created_at, expires_at, revoked_at, mfa_verified_at)
			VALUES ($1, $2, $3, now() - INTERVAL '2 hours', $4, $5, now() - INTERVAL '2 hours')
		`, staffID, tokenHash[:], csrfHash[:], expiresAt, revokedAt)
		if err != nil {
			t.Fatalf("create session fixture: %v", err)
		}
	}

	insertSession(activeStaffID, validTokenHash, validCSRFHash, validExpiry, nil)

	revokedAt := now.Add(-time.Minute)
	revokedHash := sha256.Sum256([]byte(prefix + "revoked-token"))
	insertSession(activeStaffID, revokedHash, sha256.Sum256([]byte(prefix+"revoked-csrf")), now.Add(time.Hour), &revokedAt)

	expiredHash := sha256.Sum256([]byte(prefix + "expired-token"))
	insertSession(activeStaffID, expiredHash, sha256.Sum256([]byte(prefix+"expired-csrf")), now.Add(-time.Hour), nil)

	inactiveHash := sha256.Sum256([]byte(prefix + "inactive-account-token"))
	insertSession(inactiveStaffID, inactiveHash, sha256.Sum256([]byte(prefix+"inactive-csrf")), now.Add(time.Hour), nil)

	unverifiedHash := sha256.Sum256([]byte(prefix + "unverified-mfa-session"))
	unverifiedCSRFHash := sha256.Sum256([]byte(prefix + "unverified-csrf"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_sessions (staff_id, token_hash, csrf_token_hash, expires_at)
		VALUES ($1, $2, $3, $4)
	`, activeStaffID, unverifiedHash[:], unverifiedCSRFHash[:], now.Add(time.Hour)); err != nil {
		t.Fatalf("create unverified test session: %v", err)
	}

	var lastSeenBefore time.Time
	if err := pool.QueryRow(ctx, "SELECT last_seen_at FROM staff_sessions WHERE token_hash = $1", validTokenHash[:]).Scan(&lastSeenBefore); err != nil {
		t.Fatalf("read last_seen_at before lookup: %v", err)
	}
	identity, err := repo.GetActiveSessionByTokenHash(ctx, validTokenHash)
	if err != nil {
		t.Fatalf("GetActiveSessionByTokenHash(valid): %v", err)
	}
	if identity.StaffID != activeStaffID ||
		identity.DisplayName != "Session test active" ||
		identity.Email != prefix+"active@example.test" {
		t.Fatalf("unexpected authenticated staff identity: %+v", identity)
	}
	if identity.CSRFTokenHash != validCSRFHash {
		t.Fatal("returned CSRF digest does not match stored digest")
	}
	if !identity.MFAAuthenticated {
		t.Fatal("valid session is not marked as MFA-authenticated")
	}
	if len(identity.Roles) != 1 || identity.Roles[0] != "administrator" {
		t.Fatalf("active roles = %v, want [administrator]", identity.Roles)
	}
	if identity.ExpiresAt.Before(time.Now()) {
		t.Fatal("returned valid session is already expired")
	}

	// Active assignments are read on each request, so revocation takes effect immediately.
	if _, err := pool.Exec(ctx, "UPDATE staff_role_assignments SET revoked_at = now() WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL", activeStaffID, administratorRoleID); err != nil {
		t.Fatalf("revoke administrator role: %v", err)
	}
	identityAfterRevocation, err := repo.GetActiveSessionByTokenHash(ctx, validTokenHash)
	if err != nil {
		t.Fatalf("look up session after role revocation: %v", err)
	}
	if len(identityAfterRevocation.Roles) != 0 {
		t.Fatalf("roles after revocation = %v, want none", identityAfterRevocation.Roles)
	}

	var lastSeen time.Time
	if err := pool.QueryRow(ctx, "SELECT last_seen_at FROM staff_sessions WHERE token_hash = $1", validTokenHash[:]).Scan(&lastSeen); err != nil {
		t.Fatalf("read session last_seen_at: %v", err)
	}
	if !lastSeen.Equal(lastSeenBefore) {
		t.Fatal("session lookup unexpectedly refreshed last_seen_at; only authenticated user activity may do so")
	}
	if _, err := pool.Exec(ctx, "UPDATE staff_sessions SET last_seen_at = now() - interval '1 minute' WHERE token_hash = $1", validTokenHash[:]); err != nil {
		t.Fatalf("make session last_seen_at deterministic: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT last_seen_at FROM staff_sessions WHERE token_hash = $1", validTokenHash[:]).Scan(&lastSeen); err != nil {
		t.Fatalf("read deterministic last_seen_at: %v", err)
	}
	if err := repo.TouchSessionByTokenHash(ctx, validTokenHash, 15*time.Minute); err != nil {
		t.Fatalf("TouchSessionByTokenHash(valid): %v", err)
	}
	var touchedAt time.Time
	if err := pool.QueryRow(ctx, "SELECT last_seen_at FROM staff_sessions WHERE token_hash = $1", validTokenHash[:]).Scan(&touchedAt); err != nil {
		t.Fatalf("read touched session timestamp: %v", err)
	}
	if !touchedAt.After(lastSeen) {
		t.Fatal("explicit session touch did not advance last_seen_at")
	}

	unknownHash := sha256.Sum256([]byte(prefix + "unknown-token"))
	for name, digest := range map[string][32]byte{
		"unknown token":                unknownHash,
		"revoked session":              revokedHash,
		"expired session":              expiredHash,
		"inactive staff account":       inactiveHash,
		"session without verified MFA": unverifiedHash,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := repo.GetActiveSessionByTokenHash(ctx, digest)
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("GetActiveSessionByTokenHash() error = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestRevokeSessionByTokenHash(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-session-revoke-test-%d-", time.Now().UnixNano())
	var staffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status)
		VALUES ('Session revoke test', $1, 'active')
		RETURNING id
	`, prefix+"@example.test").Scan(&staffID); err != nil {
		t.Fatalf("create staff account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID); err != nil {
			t.Errorf("cleanup staff account: %v", err)
		}
	})

	tokenHash := sha256.Sum256([]byte(prefix + "token"))
	csrfHash := sha256.Sum256([]byte(prefix + "csrf"))
	_, err := pool.Exec(ctx, `
		INSERT INTO staff_sessions (staff_id, token_hash, csrf_token_hash, expires_at)
		VALUES ($1, $2, $3, now() + INTERVAL '1 hour')
	`, staffID, tokenHash[:], csrfHash[:])
	if err != nil {
		t.Fatalf("create test session: %v", err)
	}
	if err := repo.RevokeSessionByTokenHash(ctx, tokenHash); err != nil {
		t.Fatalf("RevokeSessionByTokenHash(): %v", err)
	}
	if _, err := repo.GetActiveSessionByTokenHash(ctx, tokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked session lookup error = %v, want ErrNotFound", err)
	}
	if err := repo.RevokeSessionByTokenHash(ctx, tokenHash); err != nil {
		t.Fatalf("repeated revocation should be idempotent, got %v", err)
	}
}

// TestPasswordChangeInvalidatesPendingMFAChallengesAndRevokesSessions verifies
// that password changes invalidate both authenticated sessions and pending MFA logins.
func TestPasswordChangeInvalidatesPendingMFAChallengesAndRevokesSessions(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-password-mfa-invalidation-%d-", time.Now().UnixNano())
	var staffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status, mfa_enabled, mfa_secret_ciphertext)
		VALUES ('Password MFA invalidation', $1, 'active', TRUE, $2)
		RETURNING id
	`, prefix+"@example.test", make([]byte, 48)).Scan(&staffID); err != nil {
		t.Fatalf("create MFA-enabled staff account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID); err != nil {
			t.Errorf("cleanup password/MFA invalidation account: %v", err)
		}
	})

	tokenHash := sha256.Sum256([]byte(prefix + "session"))
	csrfHash := sha256.Sum256([]byte(prefix + "csrf"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_sessions (staff_id, token_hash, csrf_token_hash, expires_at, mfa_verified_at)
		VALUES ($1, $2, $3, now() + INTERVAL '1 hour', now())
	`, staffID, tokenHash[:], csrfHash[:]); err != nil {
		t.Fatalf("create active session: %v", err)
	}
	challengeHash := sha256.Sum256([]byte(prefix + "challenge"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges (token_hash, staff_id, challenge_type, expires_at)
		VALUES ($1, $2, 'login', now() + INTERVAL '5 minutes')
	`, challengeHash[:], staffID); err != nil {
		t.Fatalf("create pending MFA challenge: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_device_rotations (staff_id, pending_secret_ciphertext, expires_at)
		VALUES ($1, $2, now() + INTERVAL '5 minutes')
	`, staffID, make([]byte, 48)); err != nil {
		t.Fatalf("create pending MFA device rotation: %v", err)
	}

	if err := repo.UpdatePasswordAndRevokeSessions(ctx, staffID, "new-password-hash"); err != nil {
		t.Fatalf("change password and revoke sessions: %v", err)
	}
	var challengeCount, activeSessionCount, pendingRotations, cancelledRotations int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_challenges WHERE staff_id = $1", staffID).Scan(&challengeCount); err != nil {
		t.Fatalf("count pending MFA challenges: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1 AND revoked_at IS NULL", staffID).Scan(&activeSessionCount); err != nil {
		t.Fatalf("count active sessions: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_device_rotations WHERE staff_id = $1 AND status = 'pending'", staffID).Scan(&pendingRotations); err != nil {
		t.Fatalf("count pending MFA device rotations: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM staff_mfa_device_rotations
		WHERE staff_id = $1 AND status = 'cancelled'
		  AND pending_secret_ciphertext IS NULL AND finished_at IS NOT NULL
	`, staffID).Scan(&cancelledRotations); err != nil {
		t.Fatalf("count cancelled MFA device rotations: %v", err)
	}
	if challengeCount != 0 || activeSessionCount != 0 || pendingRotations != 0 || cancelledRotations != 1 {
		t.Fatalf("after password change: challenges=%d active sessions=%d pending rotations=%d cancelled rotations=%d; want 0/0/0/1",
			challengeCount, activeSessionCount, pendingRotations, cancelledRotations)
	}
}

// TestConcurrentRecoveryMFALoginAndPasswordChangeCannotLeaveAnActiveSession
// covers the race where a recovery-code login overlaps a password change.
func TestConcurrentRecoveryMFALoginAndPasswordChangeCannotLeaveAnActiveSession(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-password-mfa-race-%d-", time.Now().UnixNano())
	var staffID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status, mfa_enabled, mfa_secret_ciphertext)
		VALUES ('Password MFA race', $1, 'active', TRUE, $2)
		RETURNING id
	`, prefix+"@example.test", make([]byte, 48)).Scan(&staffID); err != nil {
		t.Fatalf("create MFA-enabled staff account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID); err != nil {
			t.Errorf("cleanup password/MFA race account: %v", err)
		}
	})

	challengeHash := sha256.Sum256([]byte(prefix + "challenge"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges (token_hash, staff_id, challenge_type, expires_at)
		VALUES ($1, $2, 'login', now() + INTERVAL '5 minutes')
	`, challengeHash[:], staffID); err != nil {
		t.Fatalf("create pending MFA challenge: %v", err)
	}
	recoveryHash := sha256.Sum256([]byte(prefix + "recovery-code"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_recovery_codes (staff_id, code_hash) VALUES ($1, $2)
	`, staffID, recoveryHash[:]); err != nil {
		t.Fatalf("create recovery code: %v", err)
	}

	session := domain.StaffSession{
		StaffID:       staffID,
		TokenHash:     sha256.Sum256([]byte(prefix + "new-session")),
		CSRFTokenHash: sha256.Sum256([]byte(prefix + "new-csrf")),
		ExpiresAt:     time.Now().Add(time.Hour),
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		results <- repo.CompleteMFALogin(ctx, challengeHash, staffID, nil, &recoveryHash, session)
	}()
	go func() {
		<-start
		results <- repo.UpdatePasswordAndRevokeSessions(ctx, staffID, "changed-password-hash")
	}()
	close(start)

	var loginErr error
	for i := 0; i < 2; i++ {
		err := <-results
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatalf("concurrent password/MFA operation failed unexpectedly: %v", err)
		}
		if i == 0 {
			loginErr = err
		}
	}
	_ = loginErr // Either serialized order is valid; no session may survive the password change.
	var activeSessions int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1 AND revoked_at IS NULL", staffID).Scan(&activeSessions); err != nil {
		t.Fatalf("count active sessions after concurrent operations: %v", err)
	}
	if activeSessions != 0 {
		t.Fatalf("concurrent password change left %d active MFA session(s), want 0", activeSessions)
	}
}

func TestStaffSessionManagementIsAccountScopedAndPreservesCurrentSession(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo := newIdentityStaffAuthRepository(pool)
	prefix := fmt.Sprintf("staff-session-management-%d-", time.Now().UnixNano())
	createStaff := func(suffix string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO staff_accounts (display_name, email, account_status, mfa_enabled, mfa_secret_ciphertext)
			VALUES ($1, $2, 'active', TRUE, $3)
			RETURNING id
		`, "Session management "+suffix, prefix+suffix+"@example.test", make([]byte, 48)).Scan(&id); err != nil {
			t.Fatalf("create %s staff account: %v", suffix, err)
		}
		return id
	}
	staffID := createStaff("owner")
	otherStaffID := createStaff("other")
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id IN ($1, $2)", staffID, otherStaffID); err != nil {
			t.Errorf("cleanup session management staff accounts: %v", err)
		}
	})

	insert := func(ownerID int64, name, agent, ip string) (int64, [32]byte) {
		t.Helper()
		hash := sha256.Sum256([]byte(prefix + name + "-token"))
		csrfHash := sha256.Sum256([]byte(prefix + name + "-csrf"))
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO staff_sessions
				(staff_id, token_hash, csrf_token_hash, created_at, expires_at, last_seen_at,
				 mfa_verified_at, user_agent, ip_address)
			VALUES ($1, $2, $3, now() - INTERVAL '1 hour', now() + INTERVAL '1 hour',
			        now() - INTERVAL '1 minute', now(), $4, NULLIF($5, '')::inet)
			RETURNING id
		`, ownerID, hash[:], csrfHash[:], agent, ip).Scan(&id); err != nil {
			t.Fatalf("insert %s session: %v", name, err)
		}
		return id, hash
	}
	currentID, currentHash := insert(staffID, "current", "Current browser", "192.0.2.41")
	otherID, _ := insert(staffID, "other", "Other browser", "192.0.2.42")
	foreignID, _ := insert(otherStaffID, "foreign", "Foreign browser", "192.0.2.43")

	// Simulate a session created before the device-metadata migration. The new
	// nullable columns must not make such a session disappear or fail to scan.
	legacyHash := sha256.Sum256([]byte(prefix + "legacy-token"))
	legacyCSRFHash := sha256.Sum256([]byte(prefix + "legacy-csrf"))
	var legacyID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_sessions
			(staff_id, token_hash, csrf_token_hash, created_at, expires_at, last_seen_at, mfa_verified_at)
		VALUES ($1, $2, $3, now() - INTERVAL '1 hour', now() + INTERVAL '1 hour', now() - INTERVAL '2 minutes', now())
		RETURNING id
	`, staffID, legacyHash[:], legacyCSRFHash[:]).Scan(&legacyID); err != nil {
		t.Fatalf("insert legacy session without device metadata: %v", err)
	}

	sessions, err := repo.ListActiveSessions(ctx, staffID, currentHash, 60*time.Minute)
	if err != nil {
		t.Fatalf("list active sessions: %v", err)
	}
	if len(sessions) != 3 || !sessions[0].IsCurrent || sessions[0].ID != currentID ||
		sessions[0].UserAgent != "Current browser" || sessions[0].IPAddress != "192.0.2.41" {
		t.Fatalf("session list = %+v, want current, own other and legacy sessions", sessions)
	}
	foundLegacy := false
	for _, session := range sessions {
		if session.ID == legacyID {
			foundLegacy = session.UserAgent == "" && session.IPAddress == ""
		}
	}
	if !foundLegacy {
		t.Fatalf("legacy session without device columns was not preserved: %+v", sessions)
	}

	if _, err := repo.RevokeSessionByID(ctx, staffID, foreignID, currentHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke another user's session returned %v, want ErrNotFound", err)
	}
	var foreignStillActive bool
	if err := pool.QueryRow(ctx, "SELECT revoked_at IS NULL FROM staff_sessions WHERE id = $1", foreignID).Scan(&foreignStillActive); err != nil {
		t.Fatalf("check foreign session after denied revoke: %v", err)
	}
	if !foreignStillActive {
		t.Fatal("attempt to revoke a foreign session changed its state")
	}

	wasCurrent, err := repo.RevokeSessionByID(ctx, staffID, otherID, currentHash)
	if err != nil || wasCurrent {
		t.Fatalf("revoke own other session = (%v, %v), want (false, nil)", wasCurrent, err)
	}
	thirdID, _ := insert(staffID, "third", "", "")
	revoked, err := repo.RevokeOtherSessions(ctx, staffID, currentHash)
	if err != nil || revoked != 2 {
		t.Fatalf("revoke other sessions = (%d, %v), want (2, nil)", revoked, err)
	}
	var currentActive, thirdRevoked bool
	if err := pool.QueryRow(ctx, "SELECT revoked_at IS NULL FROM staff_sessions WHERE id = $1", currentID).Scan(&currentActive); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM staff_sessions WHERE id = $1", thirdID).Scan(&thirdRevoked); err != nil {
		t.Fatal(err)
	}
	if !currentActive || !thirdRevoked {
		t.Fatalf("current active/third revoked = %v/%v, want true/true", currentActive, thirdRevoked)
	}
	wasCurrent, err = repo.RevokeSessionByID(ctx, staffID, currentID, currentHash)
	if err != nil || !wasCurrent {
		t.Fatalf("revoke current session = (%v, %v), want (true, nil)", wasCurrent, err)
	}
}
