package repository

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	appauth "github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestMFAChallengeCreationIsBoundToPasswordVersion(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("mfa-auth-version-create-%d", time.Now().UnixNano())
	staffID := createMFAResetStaff(t, ctx, pool, "MFA auth version target", suffix+"@example.test", "old-password-hash", true)
	cleanupMFAResetStaff(t, pool, staffID)

	repo := newIdentityStaffAuthRepository(pool)
	credentials, err := repo.GetCredentialsByID(ctx, staffID)
	if err != nil {
		t.Fatalf("read initial credentials: %v", err)
	}
	if credentials.AuthVersion <= 0 {
		t.Fatalf("initial auth version = %d, want positive version", credentials.AuthVersion)
	}
	oldChallengeHash := sha256.Sum256([]byte(suffix + "-old-challenge"))
	oldChallenge := domain.StaffMFAChallenge{
		StaffID: staffID, AuthVersion: credentials.AuthVersion,
		Type: "login", ExpiresAt: time.Now().Add(5 * time.Minute),
	}

	start := make(chan struct{})
	createResult := make(chan error, 1)
	changeResult := make(chan error, 1)
	go func() {
		<-start
		createResult <- repo.CreateMFAChallenge(ctx, oldChallengeHash, oldChallenge)
	}()
	go func() {
		<-start
		changeResult <- repo.UpdatePasswordAndRevokeSessions(ctx, staffID, "new-password-hash")
	}()
	close(start)

	createErr := <-createResult
	if err := <-changeResult; err != nil {
		t.Fatalf("concurrent password change: %v", err)
	}
	if createErr != nil && !errors.Is(createErr, ErrConflict) {
		t.Fatalf("concurrent old challenge creation error = %v, want success or ErrConflict", createErr)
	}

	var challengeCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_challenges WHERE staff_id = $1", staffID).Scan(&challengeCount); err != nil {
		t.Fatalf("count challenges after credential change: %v", err)
	}
	if challengeCount != 0 {
		t.Fatalf("old login proof left %d challenge(s) after password change, want 0", challengeCount)
	}

	updated, err := repo.GetCredentialsByID(ctx, staffID)
	if err != nil {
		t.Fatalf("read credentials after password change: %v", err)
	}
	if updated.AuthVersion != credentials.AuthVersion+1 {
		t.Fatalf("auth version after password change = %d, want %d", updated.AuthVersion, credentials.AuthVersion+1)
	}

	newChallengeHash := sha256.Sum256([]byte(suffix + "-new-challenge"))
	newChallenge := domain.StaffMFAChallenge{
		StaffID: staffID, AuthVersion: updated.AuthVersion,
		Type: "login", ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	if err := repo.CreateMFAChallenge(ctx, newChallengeHash, newChallenge); err != nil {
		t.Fatalf("create challenge using the current password version: %v", err)
	}
	stored, err := repo.GetMFAChallenge(ctx, newChallengeHash)
	if err != nil {
		t.Fatalf("read challenge using the current password version: %v", err)
	}
	if stored.AuthVersion != updated.AuthVersion {
		t.Fatalf("stored challenge auth version = %d, want %d", stored.AuthVersion, updated.AuthVersion)
	}
	counter := time.Now().Unix() / 30
	session := domain.StaffSession{
		StaffID:       staffID,
		AuthVersion:   updated.AuthVersion,
		TokenHash:     sha256.Sum256([]byte(suffix + "-new-session")),
		CSRFTokenHash: sha256.Sum256([]byte(suffix + "-new-csrf")),
		ExpiresAt:     time.Now().Add(time.Hour),
	}
	if err := repo.CompleteMFALogin(ctx, newChallengeHash, staffID, &counter, nil, session); err != nil {
		t.Fatalf("complete MFA using a fresh challenge after password change: %v", err)
	}
}

func TestMFAChallengeCannotBecomeValidAgainAfterDeactivationAndReactivation(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("mfa-auth-version-status-%d", time.Now().UnixNano())
	adminID, _, _ := assignAndCreateMFAAdmin(t, ctx, pool, suffix+"-admin")
	targetID := createMFAResetStaff(t, ctx, pool, "MFA status target", suffix+"@example.test", "target-password-hash", true)
	cleanupMFAResetStaff(t, pool, adminID, targetID)

	authRepo := newIdentityStaffAuthRepository(pool)
	adminRepo := newIdentityStaffAccountsRepository(pool)
	initial, err := authRepo.GetCredentialsByID(ctx, targetID)
	if err != nil {
		t.Fatalf("read initial target credentials: %v", err)
	}
	oldChallengeHash := sha256.Sum256([]byte(suffix + "-old-challenge"))
	oldChallenge := domain.StaffMFAChallenge{
		StaffID: targetID, AuthVersion: initial.AuthVersion,
		Type: "login", ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	if err := authRepo.CreateMFAChallenge(ctx, oldChallengeHash, oldChallenge); err != nil {
		t.Fatalf("create original challenge: %v", err)
	}

	if err := adminRepo.SetStaffAccountStatus(ctx, adminID, targetID, "inactive"); err != nil {
		t.Fatalf("deactivate target account: %v", err)
	}
	if err := adminRepo.SetStaffAccountStatus(ctx, adminID, targetID, "active"); err != nil {
		t.Fatalf("reactivate target account: %v", err)
	}
	reactivated, err := authRepo.GetCredentialsByID(ctx, targetID)
	if err != nil {
		t.Fatalf("read reactivated target credentials: %v", err)
	}
	if reactivated.AuthVersion != initial.AuthVersion+2 {
		t.Fatalf("auth version after deactivate/reactivate = %d, want %d",
			reactivated.AuthVersion, initial.AuthVersion+2)
	}
	if _, err := authRepo.GetMFAChallenge(ctx, oldChallengeHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old challenge after reactivation error = %v, want ErrNotFound", err)
	}
	if err := authRepo.CreateMFAChallenge(ctx, sha256.Sum256([]byte(suffix+"-recreated-old")), oldChallenge); !errors.Is(err, ErrConflict) {
		t.Fatalf("recreate challenge with pre-deactivation version error = %v, want ErrConflict", err)
	}
	newChallenge := domain.StaffMFAChallenge{
		StaffID: targetID, AuthVersion: reactivated.AuthVersion,
		Type: "login", ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	if err := authRepo.CreateMFAChallenge(ctx, sha256.Sum256([]byte(suffix+"-new")), newChallenge); err != nil {
		t.Fatalf("create challenge after reactivation with current version: %v", err)
	}
}

func TestGetMFAChallengeRejectsExpiredAndConsumedChallenges(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("mfa-expired-consumed-%d", time.Now().UnixNano())
	staffID := createMFAResetStaff(t, ctx, pool, "MFA expiry target", suffix+"@example.test", "password-hash", true)
	cleanupMFAResetStaff(t, pool, staffID)
	repo := newIdentityStaffAuthRepository(pool)

	expiredHash := sha256.Sum256([]byte(suffix + "-expired"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges
			(token_hash, staff_id, auth_version, challenge_type, created_at, expires_at)
		VALUES ($1, $2, 1, 'login', now() - INTERVAL '2 minutes', now() - INTERVAL '1 minute')
	`, expiredHash[:], staffID); err != nil {
		t.Fatalf("insert expired challenge: %v", err)
	}
	consumedHash := sha256.Sum256([]byte(suffix + "-consumed"))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_challenges
			(token_hash, staff_id, auth_version, challenge_type, created_at, expires_at, consumed_at)
		VALUES ($1, $2, 1, 'login', now(), now() + INTERVAL '1 minute', now())
	`, consumedHash[:], staffID); err != nil {
		t.Fatalf("insert consumed challenge: %v", err)
	}
	for name, challengeHash := range map[string][32]byte{
		"expired":  expiredHash,
		"consumed": consumedHash,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := repo.GetMFAChallenge(ctx, challengeHash); !errors.Is(err, ErrNotFound) {
				t.Fatalf("GetMFAChallenge() error = %v, want ErrNotFound", err)
			}
			if _, err := repo.GetMFAChallengeStaffID(ctx, challengeHash); !errors.Is(err, ErrNotFound) {
				t.Fatalf("GetMFAChallengeStaffID() error = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestVerifyMFARaceWithAdministrativeCredentialChangesCannotLeaveSession(t *testing.T) {
	tests := []struct {
		name   string
		change func(context.Context, *identityStaffAuthRepositoryHarness, *identityStaffAccountsRepositoryHarness, int64, int64) error
	}{
		{
			name: "self-service password change",
			change: func(ctx context.Context, authRepo *identityStaffAuthRepositoryHarness, _ *identityStaffAccountsRepositoryHarness, _ int64, targetID int64) error {
				return authRepo.UpdatePasswordAndRevokeSessions(ctx, targetID, "new-password-hash")
			},
		},
		{
			name: "administrative password reset",
			change: func(ctx context.Context, _ *identityStaffAuthRepositoryHarness, repo *identityStaffAccountsRepositoryHarness, adminID, targetID int64) error {
				return repo.ResetStaffPassword(ctx, adminID, targetID, "new-temporary-password-hash")
			},
		},
		{
			name: "account deactivation",
			change: func(ctx context.Context, _ *identityStaffAuthRepositoryHarness, repo *identityStaffAccountsRepositoryHarness, adminID, targetID int64) error {
				return repo.SetStaffAccountStatus(ctx, adminID, targetID, "inactive")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := integrationPool(t)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			suffix := fmt.Sprintf("mfa-verify-race-%d", time.Now().UnixNano())
			adminID, _, _ := assignAndCreateMFAAdmin(t, ctx, pool, suffix+"-admin")
			targetID := createMFAResetStaff(t, ctx, pool, "MFA race target", suffix+"@example.test", "old-password-hash", true)
			cleanupMFAResetStaff(t, pool, adminID, targetID)

			repo := newIdentityStaffAuthRepository(pool)
			managementRepo := newIdentityStaffAccountsRepository(pool)
			challengeToken, challengeHash, err := appauth.NewSessionToken()
			if err != nil {
				t.Fatalf("generate MFA challenge token: %v", err)
			}
			credentials, err := repo.GetCredentialsByID(ctx, targetID)
			if err != nil {
				t.Fatalf("read target credentials: %v", err)
			}
			challenge := domain.StaffMFAChallenge{
				StaffID: targetID, AuthVersion: credentials.AuthVersion,
				Type: "login", ExpiresAt: time.Now().Add(5 * time.Minute),
			}
			if err := repo.CreateMFAChallenge(ctx, challengeHash, challenge); err != nil {
				t.Fatalf("create MFA challenge: %v", err)
			}
			const recoveryCode = "ABCDEFGH234567XY"
			recoveryHash := sha256.Sum256([]byte(recoveryCode))
			if _, err := pool.Exec(ctx,
				"INSERT INTO staff_mfa_recovery_codes (staff_id, code_hash) VALUES ($1, $2)",
				targetID, recoveryHash[:],
			); err != nil {
				t.Fatalf("create one-time recovery code: %v", err)
			}

			sessionToken, sessionHash, err := appauth.NewSessionToken()
			if err != nil {
				t.Fatalf("generate MFA session token: %v", err)
			}
			csrfToken, csrfHash, err := appauth.NewSessionToken()
			if err != nil {
				t.Fatalf("generate MFA CSRF token: %v", err)
			}
			_ = challengeToken
			_ = sessionToken
			_ = csrfToken
			session := domain.StaffSession{
				StaffID: targetID, AuthVersion: credentials.AuthVersion,
				TokenHash: sessionHash, CSRFTokenHash: csrfHash,
				ExpiresAt: time.Now().Add(time.Hour),
			}

			start := make(chan struct{})
			verifyResult := make(chan error, 1)
			changeResult := make(chan error, 1)
			go func() {
				<-start
				verifyResult <- repo.CompleteMFALogin(ctx, challengeHash, targetID, nil, &recoveryHash, session)
			}()
			go func() {
				<-start
				changeResult <- tt.change(ctx, repo, managementRepo, adminID, targetID)
			}()
			close(start)

			verifyErr := <-verifyResult
			if verifyErr != nil && !errors.Is(verifyErr, ErrNotFound) {
				t.Fatalf("concurrent CompleteMFALogin() error = %v, want success or invalidated challenge", verifyErr)
			}
			if err := <-changeResult; err != nil {
				t.Fatalf("concurrent account change: %v", err)
			}

			var activeSessions int
			if err := pool.QueryRow(ctx,
				"SELECT count(*) FROM staff_sessions WHERE staff_id = $1 AND revoked_at IS NULL",
				targetID,
			).Scan(&activeSessions); err != nil {
				t.Fatalf("count active sessions after concurrent operations: %v", err)
			}
			if activeSessions != 0 {
				t.Fatalf("concurrent %s left %d active MFA session(s), want 0", tt.name, activeSessions)
			}
			if _, err := repo.GetMFAChallenge(ctx, challengeHash); !errors.Is(err, ErrNotFound) {
				t.Fatalf("old challenge after concurrent %s error = %v, want ErrNotFound", tt.name, err)
			}
		})
	}
}

func TestMFAAuthenticationWorksAfterAdministrativePasswordReset(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("mfa-auth-after-admin-reset-%d", time.Now().UnixNano())
	adminID, _, _ := assignAndCreateMFAAdmin(t, ctx, pool, suffix+"-admin")
	targetEmail := suffix + "@example.test"
	targetID := createMFAResetStaff(t, ctx, pool, "MFA post-reset target", targetEmail, "old-password-hash", true)
	cleanupMFAResetStaff(t, pool, adminID, targetID)

	const newPassword = "Fresh temporary password for MFA login"
	newPasswordHash, err := appauth.HashPassword(newPassword)
	if err != nil {
		t.Fatalf("hash replacement password: %v", err)
	}
	managementRepo := newIdentityStaffAccountsRepository(pool)
	if err := managementRepo.ResetStaffPassword(ctx, adminID, targetID, newPasswordHash); err != nil {
		t.Fatalf("administratively reset password: %v", err)
	}

	authRepo := newIdentityStaffAuthRepository(pool)
	credentials, err := authRepo.GetCredentialsByEmail(ctx, targetEmail)
	if err != nil {
		t.Fatalf("load credentials after administrative password reset: %v", err)
	}
	if credentials.PasswordHash != newPasswordHash || credentials.MustChangePassword != true {
		t.Fatalf("unexpected replacement credentials: must_change_password=%v", credentials.MustChangePassword)
	}

	challengeToken, challengeHash, err := appauth.NewSessionToken()
	if err != nil {
		t.Fatalf("generate fresh MFA challenge token: %v", err)
	}
	_ = challengeToken
	challenge := domain.StaffMFAChallenge{
		StaffID: targetID, AuthVersion: credentials.AuthVersion,
		Type: "login", ExpiresAt: time.Now().Add(5 * time.Minute),
	}
	if err := authRepo.CreateMFAChallenge(ctx, challengeHash, challenge); err != nil {
		t.Fatalf("create MFA challenge after administrative password reset: %v", err)
	}

	const recoveryCode = "ABCDEFGH234567XY"
	recoveryHash := sha256.Sum256([]byte(recoveryCode))
	if _, err := pool.Exec(ctx,
		"INSERT INTO staff_mfa_recovery_codes (staff_id, code_hash) VALUES ($1, $2)",
		targetID, recoveryHash[:],
	); err != nil {
		t.Fatalf("insert fresh recovery code: %v", err)
	}

	sessionToken, sessionHash, err := appauth.NewSessionToken()
	if err != nil {
		t.Fatalf("generate fresh MFA session token: %v", err)
	}
	csrfToken, csrfHash, err := appauth.NewSessionToken()
	if err != nil {
		t.Fatalf("generate fresh MFA CSRF token: %v", err)
	}
	_ = sessionToken
	_ = csrfToken
	session := domain.StaffSession{
		StaffID: targetID, AuthVersion: credentials.AuthVersion,
		TokenHash: sessionHash, CSRFTokenHash: csrfHash,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := authRepo.CompleteMFALogin(ctx, challengeHash, targetID, nil, &recoveryHash, session); err != nil {
		t.Fatalf("complete fresh MFA login after administrative password reset: %v", err)
	}

	var activeSessions int
	if err := pool.QueryRow(ctx,
		"SELECT count(*) FROM staff_sessions WHERE staff_id = $1 AND revoked_at IS NULL",
		targetID,
	).Scan(&activeSessions); err != nil {
		t.Fatalf("count sessions after fresh MFA login: %v", err)
	}
	if activeSessions != 1 {
		t.Fatalf("active sessions after fresh MFA login = %d, want 1", activeSessions)
	}
}
