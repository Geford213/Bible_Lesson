package repository

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	appauth "github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func createMFAResetStaff(t *testing.T, ctx context.Context, pool *pgxpool.Pool, displayName, email, passwordHash string, mfaEnabled bool) int64 {
	t.Helper()
	var ciphertext any
	if mfaEnabled {
		ciphertext = make([]byte, 48)
	}
	var id int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (
			display_name, email, password_hash, account_status,
			mfa_enabled, mfa_secret_ciphertext
		)
		VALUES ($1, $2, $3, 'active', $4, $5)
		RETURNING id
	`, displayName, email, passwordHash, mfaEnabled, ciphertext).Scan(&id); err != nil {
		t.Fatalf("create MFA reset test staff %q: %v", email, err)
	}
	return id
}

func assignMFAResetRole(t *testing.T, ctx context.Context, pool *pgxpool.Pool, staffID int64, roleCode string) {
	t.Helper()
	_, err := pool.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id)
		VALUES ($1, (SELECT id FROM staff_roles WHERE role_code = $2), $1)
	`, staffID, roleCode)
	if err != nil {
		t.Fatalf("assign %s role to staff %d: %v", roleCode, staffID, err)
	}
}

func createMFAResetSession(t *testing.T, ctx context.Context, pool *pgxpool.Pool, staffID int64, label string, expiresAt time.Time, verified bool, revoked bool) [32]byte {
	t.Helper()
	tokenHash := sha256.Sum256([]byte("mfa-reset-session-" + label))
	csrfHash := sha256.Sum256([]byte("mfa-reset-csrf-" + label))
	var verifiedAt any
	if verified {
		verifiedAt = time.Now().Add(-time.Minute)
	}
	createdAt := time.Now()
	if !expiresAt.After(createdAt) {
		createdAt = expiresAt.Add(-time.Second)
	}
	var revokedAt any
	if revoked {
		revokedAt = createdAt
	}
	_, err := pool.Exec(ctx, `
		INSERT INTO staff_sessions (
			staff_id, token_hash, csrf_token_hash, created_at, expires_at, mfa_verified_at, revoked_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, staffID, tokenHash[:], csrfHash[:], createdAt, expiresAt, verifiedAt, revokedAt)
	if err != nil {
		t.Fatalf("create MFA reset test session %q: %v", label, err)
	}
	return tokenHash
}

func assignAndCreateMFAAdmin(t *testing.T, ctx context.Context, pool *pgxpool.Pool, suffix string) (int64, [32]byte, string) {
	t.Helper()
	email := "mfa-reset-admin-" + suffix + "@example.test"
	staffID := createMFAResetStaff(t, ctx, pool, "MFA reset administrator "+suffix, email, "", true)
	assignMFAResetRole(t, ctx, pool, staffID, "administrator")
	sessionHash := createMFAResetSession(t, ctx, pool, staffID, suffix, time.Now().Add(time.Hour), true, false)
	return staffID, sessionHash, email
}

func recordFreshMFAResetReauthentication(t *testing.T, ctx context.Context, pool *pgxpool.Pool, staffID int64, sessionHash [32]byte) int64 {
	t.Helper()
	var authVersion int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", staffID).Scan(&authVersion); err != nil {
		t.Fatalf("read administrator auth version: %v", err)
	}
	counter := time.Now().Unix() / 30
	if err := newIdentityStaffAuthRepository(pool).RecordStaffMFAReauthentication(
		ctx, staffID, sessionHash, authVersion, counter,
	); err != nil {
		t.Fatalf("record fresh administrator MFA reauthentication: %v", err)
	}
	return authVersion
}

func cleanupMFAResetStaff(t *testing.T, pool *pgxpool.Pool, ids ...int64) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		for _, id := range ids {
			if _, err := pool.Exec(ctx, "DELETE FROM audit_events WHERE entity_type = 'staff_account' AND entity_id = $1", id); err != nil {
				t.Errorf("cleanup MFA reset audit for staff %d: %v", id, err)
			}
		}
		if _, err := pool.Exec(ctx, "DELETE FROM staff_role_assignments WHERE staff_id = ANY($1::bigint[])", ids); err != nil {
			t.Errorf("cleanup MFA reset roles: %v", err)
		}
		if _, err := pool.Exec(ctx, "DELETE FROM staff_accounts WHERE id = ANY($1::bigint[])", ids); err != nil {
			t.Errorf("cleanup MFA reset staff: %v", err)
		}
	})
}

func encryptMFAResetTestSecret(t *testing.T, key []byte, secret string) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	return append(nonce, gcm.Seal(nil, nonce, []byte(secret), []byte("staff-mfa-totp-v1"))...)
}

func repositoryTestTOTPCode(secret []byte, counter int64) string {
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

func repositoryTestTOTPCodeFromBase32(t *testing.T, secret string, counter int64) string {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatalf("decode new TOTP secret: %v", err)
	}
	return repositoryTestTOTPCode(raw, counter)
}

func TestResetStaffMFADeletesOldFactorsAndRequiresFreshEnrollment(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	password := "Correct horse battery staple for MFA reset"
	passwordHash, err := appauth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	actorID, actorSessionHash, _ := assignAndCreateMFAAdmin(t, ctx, pool, fmt.Sprintf("owner-%d", time.Now().UnixNano()))
	targetEmail := fmt.Sprintf("mfa-reset-target-%d@example.test", time.Now().UnixNano())
	targetID := createMFAResetStaff(t, ctx, pool, "MFA reset target", targetEmail, passwordHash, true)
	assignMFAResetRole(t, ctx, pool, targetID, "curator")
	cleanupMFAResetStaff(t, pool, actorID, targetID)

	// A fixed old secret and a real encrypted ciphertext let this test verify that
	// the reset removes the old factor rather than merely toggling a status flag.
	oldRawSecret := []byte("12345678901234567890")
	oldSecret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(oldRawSecret)
	encryptionKey := make([]byte, 32)
	for i := range encryptionKey {
		encryptionKey[i] = 0x42
	}
	oldCiphertext := encryptMFAResetTestSecret(t, encryptionKey, oldSecret)
	if _, err := pool.Exec(ctx, "UPDATE staff_accounts SET mfa_secret_ciphertext = $2, mfa_last_counter = 987654 WHERE id = $1", targetID, oldCiphertext); err != nil {
		t.Fatalf("store old MFA secret: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE staff_accounts SET mfa_challenge_last_issued_at = now() WHERE id = $1", targetID); err != nil {
		t.Fatalf("set recent MFA challenge cooldown fixture: %v", err)
	}

	// The target has two active sessions, a login challenge, a pending enrollment
	// challenge, and a one-time recovery code before the administrative reset.
	createMFAResetSession(t, ctx, pool, targetID, "target-1", time.Now().Add(time.Hour), true, false)
	createMFAResetSession(t, ctx, pool, targetID, "target-2", time.Now().Add(time.Hour), true, false)
	for i, challengeType := range []string{"login", "enroll"} {
		var pending any
		if challengeType == "enroll" {
			pending = make([]byte, 48)
		}
		challengeHash := sha256.Sum256([]byte(fmt.Sprintf("old-challenge-%d-%d", targetID, i)))
		if _, err := pool.Exec(ctx, `
			INSERT INTO staff_mfa_challenges (token_hash, staff_id, challenge_type, pending_secret_ciphertext, expires_at)
			VALUES ($1, $2, $3, $4, now() + INTERVAL '5 minutes')
		`, challengeHash[:], targetID, challengeType, pending); err != nil {
			t.Fatalf("create old %s challenge: %v", challengeType, err)
		}
	}
	oldRecoveryCode := "ABCDEFGH234567XY"
	oldRecoveryHash := sha256.Sum256([]byte(oldRecoveryCode))
	if _, err := pool.Exec(ctx, "INSERT INTO staff_mfa_recovery_codes (staff_id, code_hash) VALUES ($1, $2)", targetID, oldRecoveryHash[:]); err != nil {
		t.Fatalf("create old recovery code: %v", err)
	}
	oldTOTPCode := repositoryTestTOTPCode(oldRawSecret, time.Now().Unix()/30)
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_device_rotations (staff_id, pending_secret_ciphertext, expires_at)
		VALUES ($1, $2, now() + INTERVAL '5 minutes')
	`, targetID, make([]byte, 48)); err != nil {
		t.Fatalf("create pending device rotation fixture: %v", err)
	}

	repo := newIdentityStaffAccountsRepository(pool)
	var targetAuthVersionBeforeReset int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", targetID).Scan(&targetAuthVersionBeforeReset); err != nil {
		t.Fatalf("read target auth version before MFA reset: %v", err)
	}
	actorAuthVersion := recordFreshMFAResetReauthentication(t, ctx, pool, actorID, actorSessionHash)
	reason := "Устройство аутентификатора утеряно, резервные коды недоступны"
	if err := repo.ResetStaffMFA(ctx, actorID, targetID, actorSessionHash, actorAuthVersion, targetEmail, reason); err != nil {
		t.Fatalf("ResetStaffMFA() error = %v", err)
	}

	var mfaEnabled bool
	var secretCiphertext []byte
	var lastCounter int64
	var resetAt *time.Time
	var resetBy *int64
	var challengeCooldownCleared bool
	if err := pool.QueryRow(ctx, `
		SELECT mfa_enabled, mfa_secret_ciphertext, mfa_last_counter,
		       mfa_last_reset_at, mfa_last_reset_by_staff_id,
		       mfa_challenge_last_issued_at IS NULL
		FROM staff_accounts WHERE id = $1
	`, targetID).Scan(&mfaEnabled, &secretCiphertext, &lastCounter, &resetAt, &resetBy, &challengeCooldownCleared); err != nil {
		t.Fatalf("read reset target MFA state: %v", err)
	}
	var targetAuthVersionAfterReset int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", targetID).Scan(&targetAuthVersionAfterReset); err != nil {
		t.Fatalf("read target auth version after MFA reset: %v", err)
	}
	if targetAuthVersionAfterReset != targetAuthVersionBeforeReset+1 {
		t.Fatalf("target auth version after MFA reset = %d, want %d", targetAuthVersionAfterReset, targetAuthVersionBeforeReset+1)
	}
	if mfaEnabled || secretCiphertext != nil || lastCounter != -1 ||
		resetAt == nil || resetBy == nil || *resetBy != actorID || !challengeCooldownCleared {
		t.Fatalf("MFA reset state is incomplete: enabled=%v secret_len=%d counter=%d reset_at=%v reset_by=%v",
			mfaEnabled, len(secretCiphertext), lastCounter, resetAt, resetBy)
	}
	var activeSessions, remainingRecoveryCodes, remainingChallenges, pendingRotations, cancelledRotations int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1 AND revoked_at IS NULL", targetID).Scan(&activeSessions); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_recovery_codes WHERE staff_id = $1", targetID).Scan(&remainingRecoveryCodes); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_challenges WHERE staff_id = $1", targetID).Scan(&remainingChallenges); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_device_rotations WHERE staff_id = $1 AND status = 'pending'", targetID).Scan(&pendingRotations); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM staff_mfa_device_rotations
		WHERE staff_id = $1 AND status = 'cancelled' AND pending_secret_ciphertext IS NULL
	`, targetID).Scan(&cancelledRotations); err != nil {
		t.Fatal(err)
	}
	if activeSessions != 0 || remainingRecoveryCodes != 0 || remainingChallenges != 0 ||
		pendingRotations != 0 || cancelledRotations != 1 {
		t.Fatalf("old factors remain: active_sessions=%d recovery_codes=%d challenges=%d pending_rotations=%d cancelled_rotations=%d",
			activeSessions, remainingRecoveryCodes, remainingChallenges, pendingRotations, cancelledRotations)
	}
	var auditCount int
	var auditReason string
	if err := pool.QueryRow(ctx, `
		SELECT count(*), max(details->>'reason')
		FROM audit_events
		WHERE actor_staff_id = $1 AND action = 'staff.mfa.reset'
		  AND entity_type = 'staff_account' AND entity_id = $2
	`, actorID, targetID).Scan(&auditCount, &auditReason); err != nil {
		t.Fatalf("read MFA reset audit: %v", err)
	}
	if auditCount != 1 || auditReason != reason {
		t.Fatalf("audit count/reason = %d/%q, want 1/%q", auditCount, auditReason, reason)
	}

	var actorDisplayName string
	if err := pool.QueryRow(ctx, "SELECT display_name FROM staff_accounts WHERE id = $1", actorID).Scan(&actorDisplayName); err != nil {
		t.Fatalf("read administrator display name: %v", err)
	}
	staffList, err := repo.ListStaffAccounts(ctx, actorID)
	if err != nil {
		t.Fatalf("ListStaffAccounts() after MFA reset: %v", err)
	}
	foundResetMetadata := false
	for _, account := range staffList {
		if account.ID != targetID {
			continue
		}
		foundResetMetadata = account.MFALastResetAt != nil &&
			account.MFALastResetByDisplayName != nil &&
			*account.MFALastResetByDisplayName == actorDisplayName &&
			!account.MFAEnabled
	}
	if !foundResetMetadata {
		t.Fatal("staff account API did not expose MFA status, reset date and resetter")
	}

	var auditDetails string
	if err := pool.QueryRow(ctx, `
		SELECT details::text
		FROM audit_events
		WHERE actor_staff_id = $1 AND action = 'staff.mfa.reset'
		  AND entity_type = 'staff_account' AND entity_id = $2
	`, actorID, targetID).Scan(&auditDetails); err != nil {
		t.Fatalf("read MFA reset audit details: %v", err)
	}
	for name, secret := range map[string]string{
		"old TOTP secret":   oldSecret,
		"old TOTP code":     oldTOTPCode,
		"old recovery code": oldRecoveryCode,
	} {
		if strings.Contains(auditDetails, secret) {
			t.Fatalf("audit details unexpectedly contain %s", name)
		}
	}
	for _, expected := range []string{"totp_secret_deleted", "totp_counter_reset", "sessions_revoked", "recovery_codes_deleted", "challenges_invalidated", "pending_rotations_invalidated"} {
		if !strings.Contains(auditDetails, expected) {
			t.Fatalf("audit details are missing %q: %s", expected, auditDetails)
		}
	}

	// The Identity & Access application creates an enrollment challenge after
	// password verification. The repository test verifies the persisted enrollment
	// transaction, exact auth-version binding, recovery hashes and session creation.
	staffAuthRepo := newIdentityStaffAuthRepository(pool)
	credentials, err := staffAuthRepo.GetCredentialsByEmail(ctx, targetEmail)
	if err != nil {
		t.Fatalf("read target credentials after reset: %v", err)
	}
	if credentials.MFAEnabled {
		t.Fatal("reset account still reports MFA enabled")
	}
	if credentials.AuthVersion != targetAuthVersionAfterReset {
		t.Fatalf("post-reset credentials auth version = %d, want %d", credentials.AuthVersion, targetAuthVersionAfterReset)
	}

	newTOTPSecret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("ABCDEFGHIJKLMNOPQRST"))
	newTOTPSecretCiphertext := encryptMFAResetTestSecret(t, encryptionKey, newTOTPSecret)
	enrollToken, enrollHash, err := appauth.NewSessionToken()
	if err != nil {
		t.Fatalf("generate post-reset enrollment challenge: %v", err)
	}
	_ = enrollToken
	enrollChallenge := domain.StaffMFAChallenge{
		StaffID: targetID, AuthVersion: credentials.AuthVersion,
		Type: "enroll", PendingSecretCiphertext: newTOTPSecretCiphertext,
		ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	if err := staffAuthRepo.CreateMFAChallenge(ctx, enrollHash, enrollChallenge); err != nil {
		t.Fatalf("create fresh enrollment challenge after reset: %v", err)
	}

	newCounter := time.Now().Unix() / 30
	recoveryHashes := make([][32]byte, 10)
	issuedRecoveryCodes := make([]string, 10)
	for i := range recoveryHashes {
		raw := []byte(fmt.Sprintf("%010d%010d", i, targetID))
		encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
		normalized := strings.ToUpper(encoded[:16])
		issuedRecoveryCodes[i] = normalized[:4] + "-" + normalized[4:8] + "-" + normalized[8:12] + "-" + normalized[12:]
		recoveryHashes[i] = sha256.Sum256([]byte(normalized))
	}
	sessionToken, sessionHash, err := appauth.NewSessionToken()
	if err != nil {
		t.Fatalf("generate post-reset authenticated session: %v", err)
	}
	csrfToken, csrfHash, err := appauth.NewSessionToken()
	if err != nil {
		t.Fatalf("generate post-reset CSRF token: %v", err)
	}
	_ = sessionToken
	_ = csrfToken
	session := domain.StaffSession{
		StaffID: targetID, AuthVersion: credentials.AuthVersion,
		TokenHash: sessionHash, CSRFTokenHash: csrfHash,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := staffAuthRepo.CompleteMFAEnrollment(
		ctx, enrollHash, targetID, newTOTPSecretCiphertext, newCounter, recoveryHashes, session,
	); err != nil {
		t.Fatalf("persist fresh MFA enrollment after reset: %v", err)
	}
	if len(issuedRecoveryCodes) != 10 {
		t.Fatalf("fresh recovery codes = %d, want 10", len(issuedRecoveryCodes))
	}
	for _, code := range issuedRecoveryCodes {
		if code == oldRecoveryCode {
			t.Fatal("fresh recovery codes unexpectedly reused an old code")
		}
	}

	if err := pool.QueryRow(ctx, `
		SELECT mfa_enabled AND mfa_secret_ciphertext IS NOT NULL
		FROM staff_accounts WHERE id = $1
	`, targetID).Scan(&mfaEnabled); err != nil {
		t.Fatal(err)
	}
	if !mfaEnabled {
		t.Fatal("successful new enrollment did not re-enable MFA")
	}
	var newRecoveryCount, newVerifiedSessions int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_recovery_codes WHERE staff_id = $1", targetID).Scan(&newRecoveryCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1 AND revoked_at IS NULL AND mfa_verified_at IS NOT NULL", targetID).Scan(&newVerifiedSessions); err != nil {
		t.Fatal(err)
	}
	if newRecoveryCount != 10 || newVerifiedSessions != 1 {
		t.Fatalf("new enrollment counts: recovery=%d verified_sessions=%d, want 10/1",
			newRecoveryCount, newVerifiedSessions)
	}
	identity, err := staffAuthRepo.GetActiveSessionByTokenHash(ctx, sessionHash)
	if err != nil {
		t.Fatalf("look up freshly enrolled MFA session: %v", err)
	}
	if !identity.MFAAuthenticated {
		t.Fatal("fresh enrollment session is not marked as MFA-authenticated")
	}

	if err := repo.ResetStaffMFA(ctx, actorID, targetID, actorSessionHash, actorAuthVersion, targetEmail, reason); !errors.Is(err, domain.ErrRateLimited) {
		t.Fatalf("immediate repeated administrative reset error = %v, want rate limited", err)
	}
}

func TestResetStaffMFADeniesSelfNonAdminCuratorAndUnverifiedSessions(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	targetEmail := fmt.Sprintf("mfa-reset-denial-target-%d@example.test", time.Now().UnixNano())
	targetID := createMFAResetStaff(t, ctx, pool, "MFA reset denial target", targetEmail, "", true)

	employeeID := createMFAResetStaff(t, ctx, pool, "MFA reset employee", fmt.Sprintf("mfa-reset-employee-%d@example.test", time.Now().UnixNano()), "", true)
	curatorID := createMFAResetStaff(t, ctx, pool, "MFA reset curator", fmt.Sprintf("mfa-reset-curator-%d@example.test", time.Now().UnixNano()), "", true)
	assignMFAResetRole(t, ctx, pool, curatorID, "curator")
	adminWithoutMFAID := createMFAResetStaff(t, ctx, pool, "MFA reset no MFA admin", fmt.Sprintf("mfa-reset-no-mfa-%d@example.test", time.Now().UnixNano()), "", false)
	assignMFAResetRole(t, ctx, pool, adminWithoutMFAID, "administrator")

	// Give each actor exactly the session whose property is being tested.
	adminExpiredID := createMFAResetStaff(t, ctx, pool, "MFA reset expired admin", fmt.Sprintf("mfa-reset-expired-%d@example.test", time.Now().UnixNano()), "", true)
	assignMFAResetRole(t, ctx, pool, adminExpiredID, "administrator")
	expiredHash := createMFAResetSession(t, ctx, pool, adminExpiredID, "expired-only", time.Now().Add(-time.Minute), true, false)

	adminRevokedID := createMFAResetStaff(t, ctx, pool, "MFA reset revoked admin", fmt.Sprintf("mfa-reset-revoked-%d@example.test", time.Now().UnixNano()), "", true)
	assignMFAResetRole(t, ctx, pool, adminRevokedID, "administrator")
	revokedHash := createMFAResetSession(t, ctx, pool, adminRevokedID, "revoked-only", time.Now().Add(time.Hour), true, true)

	adminUnverifiedSessionID := createMFAResetStaff(t, ctx, pool, "MFA reset unverified session admin", fmt.Sprintf("mfa-reset-unverified-session-%d@example.test", time.Now().UnixNano()), "", true)
	assignMFAResetRole(t, ctx, pool, adminUnverifiedSessionID, "administrator")
	unverifiedMFAHash := createMFAResetSession(t, ctx, pool, adminUnverifiedSessionID, "unverified-mfa-session", time.Now().Add(time.Hour), false, false)

	adminInactiveID, inactiveHash, _ := assignAndCreateMFAAdmin(t, ctx, pool, fmt.Sprintf("inactive-%d", time.Now().UnixNano()))
	inactiveAuthVersion := recordFreshMFAResetReauthentication(t, ctx, pool, adminInactiveID, inactiveHash)
	if _, err := pool.Exec(ctx, "UPDATE staff_accounts SET account_status = 'inactive' WHERE id = $1", adminInactiveID); err != nil {
		t.Fatalf("deactivate administrator fixture: %v", err)
	}

	adminLiveID, liveHash, adminLiveEmail := assignAndCreateMFAAdmin(t, ctx, pool, fmt.Sprintf("live-%d", time.Now().UnixNano()))
	liveAuthVersion := recordFreshMFAResetReauthentication(t, ctx, pool, adminLiveID, liveHash)
	unverifiedHash := createMFAResetSession(t, ctx, pool, adminWithoutMFAID, "unverified-admin", time.Now().Add(time.Hour), false, false)
	employeeHash := createMFAResetSession(t, ctx, pool, employeeID, "employee", time.Now().Add(time.Hour), true, false)
	curatorHash := createMFAResetSession(t, ctx, pool, curatorID, "curator", time.Now().Add(time.Hour), true, false)
	cleanupMFAResetStaff(t, pool, targetID, employeeID, curatorID, adminWithoutMFAID, adminExpiredID, adminRevokedID, adminUnverifiedSessionID, adminInactiveID, adminLiveID)

	repo := newIdentityStaffAccountsRepository(pool)
	reason := "Сотрудник потерял устройство"
	tests := []struct {
		name      string
		actorID   int64
		hash      [32]byte
		targetID  int64
		email     string
		wantError error
	}{
		{name: "self reset", actorID: adminLiveID, hash: liveHash, targetID: adminLiveID, email: adminLiveEmail, wantError: ErrInvalidInput},
		{name: "ordinary employee", actorID: employeeID, hash: employeeHash, targetID: targetID, email: targetEmail, wantError: ErrInvalidState},
		{name: "curator", actorID: curatorID, hash: curatorHash, targetID: targetID, email: targetEmail, wantError: ErrInvalidState},
		{name: "administrator account with MFA but session without MFA", actorID: adminUnverifiedSessionID, hash: unverifiedMFAHash, targetID: targetID, email: targetEmail, wantError: ErrInvalidState},
		{name: "inactive administrator with previously MFA-verified session", actorID: adminInactiveID, hash: inactiveHash, targetID: targetID, email: targetEmail, wantError: ErrInvalidState},
		{name: "administrator without verified MFA session", actorID: adminWithoutMFAID, hash: unverifiedHash, targetID: targetID, email: targetEmail, wantError: ErrInvalidState},
		{name: "expired administrator session", actorID: adminExpiredID, hash: expiredHash, targetID: targetID, email: targetEmail, wantError: ErrInvalidState},
		{name: "revoked administrator session", actorID: adminRevokedID, hash: revokedHash, targetID: targetID, email: targetEmail, wantError: ErrInvalidState},
		{name: "mismatched confirmation email", actorID: adminLiveID, hash: liveHash, targetID: targetID, email: "somebody-else@example.test", wantError: ErrInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authVersion := int64(1)
			if tt.actorID == adminLiveID {
				authVersion = liveAuthVersion
			} else if tt.actorID == adminInactiveID {
				authVersion = inactiveAuthVersion
			}
			err := repo.ResetStaffMFA(ctx, tt.actorID, tt.targetID, tt.hash, authVersion, tt.email, reason)
			if !errors.Is(err, tt.wantError) {
				t.Fatalf("ResetStaffMFA() error = %v, want %v", err, tt.wantError)
			}
		})
	}
	var targetMFAEnabled bool
	if err := pool.QueryRow(ctx, "SELECT mfa_enabled FROM staff_accounts WHERE id = $1", targetID).Scan(&targetMFAEnabled); err != nil {
		t.Fatal(err)
	}
	if !targetMFAEnabled {
		t.Fatal("denied administrative reset unexpectedly changed the target MFA state")
	}
}

func TestConcurrentMFARestsCannotDisableTheLastEnabledAdministrator(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	adminA, sessionA, emailA := assignAndCreateMFAAdmin(t, ctx, pool, fmt.Sprintf("parallel-a-%d", time.Now().UnixNano()))
	adminB, sessionB, emailB := assignAndCreateMFAAdmin(t, ctx, pool, fmt.Sprintf("parallel-b-%d", time.Now().UnixNano()))
	cleanupMFAResetStaff(t, pool, adminA, adminB)

	repo := newIdentityStaffAccountsRepository(pool)
	authVersionA := recordFreshMFAResetReauthentication(t, ctx, pool, adminA, sessionA)
	authVersionB := recordFreshMFAResetReauthentication(t, ctx, pool, adminB, sessionB)
	type result struct {
		err error
	}
	results := make(chan result, 2)
	go func() {
		results <- result{err: repo.ResetStaffMFA(ctx, adminA, adminB, sessionA, authVersionA, emailB, "Проверка параллельного сброса A в B")}
	}()
	go func() {
		results <- result{err: repo.ResetStaffMFA(ctx, adminB, adminA, sessionB, authVersionB, emailA, "Проверка параллельного сброса B в A")}
	}()

	successes := 0
	for i := 0; i < 2; i++ {
		got := <-results
		if got.err == nil {
			successes++
		} else if !errors.Is(got.err, ErrInvalidState) {
			t.Fatalf("concurrent ResetStaffMFA() error = %v, want success or ErrInvalidState", got.err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful concurrent resets = %d, want exactly 1", successes)
	}

	var enabledAdmins, resetAuditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM staff_accounts account
		JOIN staff_role_assignments assignment ON assignment.staff_id = account.id
		JOIN staff_roles role ON role.id = assignment.role_id
		WHERE account.id IN ($1, $2)
		  AND assignment.revoked_at IS NULL
		  AND role.role_code = 'administrator'
		  AND account.account_status = 'active'
		  AND account.mfa_enabled = TRUE
	`, adminA, adminB).Scan(&enabledAdmins); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE action = 'staff.mfa.reset'
		  AND entity_type = 'staff_account'
		  AND entity_id IN ($1, $2)
	`, adminA, adminB).Scan(&resetAuditCount); err != nil {
		t.Fatal(err)
	}
	if enabledAdmins != 1 || resetAuditCount != 1 {
		t.Fatalf("enabled administrators/audit resets = %d/%d, want 1/1", enabledAdmins, resetAuditCount)
	}
}

func TestStaffMFAResetHasPerAdministratorCooldown(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	actorID, sessionHash, _ := assignAndCreateMFAAdmin(t, ctx, pool, fmt.Sprintf("cooldown-%d", time.Now().UnixNano()))
	targetA := createMFAResetStaff(t, ctx, pool, "MFA reset cooldown A", fmt.Sprintf("mfa-reset-cooldown-a-%d@example.test", time.Now().UnixNano()), "", true)
	targetB := createMFAResetStaff(t, ctx, pool, "MFA reset cooldown B", fmt.Sprintf("mfa-reset-cooldown-b-%d@example.test", time.Now().UnixNano()), "", true)
	cleanupMFAResetStaff(t, pool, actorID, targetA, targetB)
	repo := newIdentityStaffAccountsRepository(pool)

	emailA := fmt.Sprintf("mfa-reset-cooldown-a-%d@example.test", 0)
	if err := pool.QueryRow(ctx, "SELECT email FROM staff_accounts WHERE id = $1", targetA).Scan(&emailA); err != nil {
		t.Fatal(err)
	}
	emailB := fmt.Sprintf("mfa-reset-cooldown-b-%d@example.test", 0)
	if err := pool.QueryRow(ctx, "SELECT email FROM staff_accounts WHERE id = $1", targetB).Scan(&emailB); err != nil {
		t.Fatal(err)
	}
	authVersion := recordFreshMFAResetReauthentication(t, ctx, pool, actorID, sessionHash)
	reason := "Плановая проверка административного восстановления"
	if err := repo.ResetStaffMFA(ctx, actorID, targetA, sessionHash, authVersion, emailA, reason); err != nil {
		t.Fatalf("first reset: %v", err)
	}
	if err := repo.ResetStaffMFA(ctx, actorID, targetB, sessionHash, authVersion, emailB, reason); !errors.Is(err, domain.ErrRateLimited) {
		t.Fatalf("second reset error = %v, want ErrRateLimited", err)
	}
}

func TestResetStaffPasswordCancelsPendingMFARotation(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("password-reset-rotation-%d", time.Now().UnixNano())
	actorID, _, _ := assignAndCreateMFAAdmin(t, ctx, pool, suffix)
	targetID := createMFAResetStaff(t, ctx, pool, "Password reset rotation target", suffix+"@example.test", "old-password-hash", true)
	assignMFAResetRole(t, ctx, pool, targetID, "curator")
	cleanupMFAResetStaff(t, pool, actorID, targetID)

	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_device_rotations (staff_id, pending_secret_ciphertext, expires_at)
		VALUES ($1, $2, now() + INTERVAL '5 minutes')
	`, targetID, make([]byte, 48)); err != nil {
		t.Fatalf("create pending MFA rotation: %v", err)
	}
	challengeHash := sha256.Sum256([]byte(suffix + "-challenge"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges (token_hash, staff_id, challenge_type, expires_at)
		VALUES ($1, $2, 'login', now() + INTERVAL '5 minutes')
	`, challengeHash[:], targetID); err != nil {
		t.Fatalf("create pending MFA challenge: %v", err)
	}
	createMFAResetSession(t, ctx, pool, targetID, suffix+"-target", time.Now().Add(time.Hour), true, false)

	repo := newIdentityStaffAccountsRepository(pool)
	if err := repo.ResetStaffPassword(ctx, actorID, targetID, "new-temporary-password-hash"); err != nil {
		t.Fatalf("ResetStaffPassword(): %v", err)
	}
	var rotations, pending, challenges, activeSessions int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM staff_mfa_device_rotations
		WHERE staff_id = $1 AND status = 'cancelled'
		  AND pending_secret_ciphertext IS NULL AND finished_at IS NOT NULL
	`, targetID).Scan(&rotations); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_device_rotations WHERE staff_id = $1 AND status = 'pending'", targetID).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_challenges WHERE staff_id = $1", targetID).Scan(&challenges); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1 AND revoked_at IS NULL", targetID).Scan(&activeSessions); err != nil {
		t.Fatal(err)
	}
	if rotations != 1 || pending != 0 || challenges != 0 || activeSessions != 0 {
		t.Fatalf("after admin password reset: cancelled rotations=%d pending=%d challenges=%d active sessions=%d; want 1/0/0/0",
			rotations, pending, challenges, activeSessions)
	}
}

func TestStaffDeactivationCancelsPendingMFARotation(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("deactivation-rotation-%d", time.Now().UnixNano())
	actorID, _, _ := assignAndCreateMFAAdmin(t, ctx, pool, suffix)
	targetID := createMFAResetStaff(t, ctx, pool, "Deactivation rotation target", suffix+"@example.test", "password-hash", true)
	assignMFAResetRole(t, ctx, pool, targetID, "curator")
	cleanupMFAResetStaff(t, pool, actorID, targetID)

	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_device_rotations (staff_id, pending_secret_ciphertext, expires_at)
		VALUES ($1, $2, now() + INTERVAL '5 minutes')
	`, targetID, make([]byte, 48)); err != nil {
		t.Fatalf("create pending MFA rotation: %v", err)
	}
	challengeHash := sha256.Sum256([]byte(suffix + "-challenge"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges (token_hash, staff_id, challenge_type, expires_at)
		VALUES ($1, $2, 'login', now() + INTERVAL '5 minutes')
	`, challengeHash[:], targetID); err != nil {
		t.Fatalf("create pending MFA challenge: %v", err)
	}
	createMFAResetSession(t, ctx, pool, targetID, suffix+"-target", time.Now().Add(time.Hour), true, false)

	repo := newIdentityStaffAccountsRepository(pool)
	if err := repo.SetStaffAccountStatus(ctx, actorID, targetID, "inactive"); err != nil {
		t.Fatalf("SetStaffAccountStatus(inactive): %v", err)
	}
	var rotations, pending, challenges, activeSessions int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM staff_mfa_device_rotations
		WHERE staff_id = $1 AND status = 'cancelled'
		  AND pending_secret_ciphertext IS NULL AND finished_at IS NOT NULL
	`, targetID).Scan(&rotations); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_device_rotations WHERE staff_id = $1 AND status = 'pending'", targetID).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_challenges WHERE staff_id = $1", targetID).Scan(&challenges); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_sessions WHERE staff_id = $1 AND revoked_at IS NULL", targetID).Scan(&activeSessions); err != nil {
		t.Fatal(err)
	}
	if rotations != 1 || pending != 0 || challenges != 0 || activeSessions != 0 {
		t.Fatalf("after staff deactivation: cancelled rotations=%d pending=%d challenges=%d active sessions=%d; want 1/0/0/0",
			rotations, pending, challenges, activeSessions)
	}
}

func TestAdminMFARestRequiresFreshNonReusedTOTP(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	password := "Correct admin password for fresh MFA reset"
	passwordHash, err := appauth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprintf("admin-fresh-reauth-%d", time.Now().UnixNano())
	adminID := createMFAResetStaff(t, ctx, pool, "Fresh MFA reset administrator", suffix+"-admin@example.test", passwordHash, true)
	assignMFAResetRole(t, ctx, pool, adminID, "administrator")
	adminSessionHash := createMFAResetSession(t, ctx, pool, adminID, suffix+"-session", time.Now().Add(time.Hour), true, false)
	targetEmail := suffix + "-target@example.test"
	targetID := createMFAResetStaff(t, ctx, pool, "Fresh MFA reset target", targetEmail, "", true)
	assignMFAResetRole(t, ctx, pool, targetID, "curator")
	cleanupMFAResetStaff(t, pool, adminID, targetID)

	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("23456789012345678901"))
	encryptionKey := make([]byte, 32)
	for i := range encryptionKey {
		encryptionKey[i] = 0x37
	}
	ciphertext := encryptMFAResetTestSecret(t, encryptionKey, secret)
	counter := time.Now().Unix() / 30
	if _, err := pool.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_secret_ciphertext = $2, mfa_last_counter = $3 - 1
		WHERE id = $1
	`, adminID, ciphertext, counter); err != nil {
		t.Fatalf("set administrator TOTP secret and counter: %v", err)
	}

	authRepo := newIdentityStaffAuthRepository(pool)
	var authVersion int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", adminID).Scan(&authVersion); err != nil {
		t.Fatalf("read administrator auth version: %v", err)
	}
	if err := authRepo.RecordStaffMFAReauthentication(ctx, adminID, adminSessionHash, authVersion, counter); err != nil {
		t.Fatalf("record fresh administrator MFA verification: %v", err)
	}
	if err := authRepo.RecordStaffMFAReauthentication(ctx, adminID, adminSessionHash, authVersion, counter); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reusing the same TOTP counter error = %v, want ErrNotFound", err)
	}

	managementRepo := newIdentityStaffAccountsRepository(pool)
	if err := managementRepo.ResetStaffMFA(
		ctx, adminID, targetID, adminSessionHash, authVersion, targetEmail,
		"Сотрудник потерял устройство аутентификации",
	); err != nil {
		t.Fatalf("reset MFA after fresh server-side reauthentication: %v", err)
	}
}

func TestAdminMFARestRejectsStaleMFAVerificationTimestampAndCredentialChanges(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("admin-fresh-mfa-timestamp-%d", time.Now().UnixNano())
	adminID, sessionHash, _ := assignAndCreateMFAAdmin(t, ctx, pool, suffix+"-admin")
	targetEmail := suffix + "-target@example.test"
	targetID := createMFAResetStaff(t, ctx, pool, "Stale MFA timestamp target", targetEmail, "", true)
	cleanupMFAResetStaff(t, pool, adminID, targetID)

	var authVersion int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", adminID).Scan(&authVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE staff_sessions
		SET mfa_verified_at = now() - INTERVAL '6 minutes'
		WHERE staff_id = $1 AND token_hash = $2
	`, adminID, sessionHash[:]); err != nil {
		t.Fatalf("age the MFA verification timestamp: %v", err)
	}
	repo := newIdentityStaffAccountsRepository(pool)
	if err := repo.ResetStaffMFA(
		ctx, adminID, targetID, sessionHash, authVersion, targetEmail,
		"Проверка устаревшего подтверждения MFA",
	); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("reset with stale mfa_verified_at error = %v, want ErrInvalidState", err)
	}

	// A real successful reauthentication refreshes mfa_verified_at with the DB clock.
	counter := time.Now().Unix() / 30
	if err := newIdentityStaffAuthRepository(pool).RecordStaffMFAReauthentication(
		ctx, adminID, sessionHash, authVersion, counter,
	); err != nil {
		t.Fatalf("record fresh administrator MFA timestamp: %v", err)
	}
	// A credential version change after reauthentication invalidates the proof,
	// even before considering the concurrently revoked session.
	if _, err := pool.Exec(ctx,
		"UPDATE staff_accounts SET auth_version = auth_version + 1 WHERE id = $1", adminID,
	); err != nil {
		t.Fatalf("change administrator credential version: %v", err)
	}
	if err := repo.ResetStaffMFA(
		ctx, adminID, targetID, sessionHash, authVersion, targetEmail,
		"Проверка смены версии после повторной аутентификации",
	); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("reset with stale auth version error = %v, want ErrInvalidState", err)
	}
}
