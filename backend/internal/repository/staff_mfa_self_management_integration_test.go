package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	appauth "github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

func TestStaffSelfManagedMFADeviceRotationKeepsOldDeviceUntilConfirmation(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	password := "Correct horse battery staple for self MFA rotation"
	passwordHash, err := appauth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	email := "self-mfa-rotation-" + suffix + "@example.test"
	staffID := createMFAResetStaff(t, ctx, pool, "Self MFA rotation", email, passwordHash, true)
	sessionHash := createMFAResetSession(t, ctx, pool, staffID, "self-rotation-"+suffix, time.Now().Add(time.Hour), true, false)
	otherSessionHash := createMFAResetSession(t, ctx, pool, staffID, "self-rotation-other-"+suffix, time.Now().Add(time.Hour), true, false)
	cleanupMFAResetStaff(t, pool, staffID)

	key := bytes.Repeat([]byte{0x41}, 32)
	oldRawSecret := []byte("12345678901234567890")
	oldSecret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(oldRawSecret)
	oldCiphertext := encryptMFAResetTestSecret(t, key, oldSecret)
	if _, err := pool.Exec(ctx, `
		UPDATE staff_accounts
		SET mfa_secret_ciphertext = $2, mfa_last_counter = -1, mfa_enabled_at = now()
		WHERE id = $1
	`, staffID, oldCiphertext); err != nil {
		t.Fatalf("save old TOTP seed: %v", err)
	}

	oldRecoveryCode := "ABCDEFGH234567XY"
	oldRecoveryHash := sha256.Sum256([]byte(oldRecoveryCode))
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_mfa_recovery_codes (staff_id, code_hash)
		VALUES ($1, $2)
	`, staffID, oldRecoveryHash[:]); err != nil {
		t.Fatalf("store old recovery code hash: %v", err)
	}

	repo := NewStaffAuthRepository(pool)
	mfaService, err := service.NewStaffAuthServiceWithMFA(repo, key)
	if err != nil {
		t.Fatalf("create MFA service: %v", err)
	}
	currentCounter := time.Now().Unix() / 30
	currentCode := repositoryTestTOTPCode(oldRawSecret, currentCounter)

	if _, err := mfaService.StartStaffMFADeviceRotation(ctx, staffID, sessionHash, password, "000000"); !errors.Is(err, service.ErrInvalidMFAReauthentication) {
		t.Fatalf("start rotation with incorrect current TOTP error = %v, want invalid reauthentication", err)
	}
	if _, err := mfaService.StartStaffMFADeviceRotation(ctx, staffID, sessionHash, "incorrect password", currentCode); !errors.Is(err, service.ErrInvalidMFAReauthentication) {
		t.Fatalf("start rotation with incorrect password error = %v, want invalid reauthentication", err)
	}
	var pendingBeforeValidAuth int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_device_rotations WHERE staff_id = $1 AND status = 'pending'", staffID).Scan(&pendingBeforeValidAuth); err != nil {
		t.Fatal(err)
	}
	if pendingBeforeValidAuth != 0 {
		t.Fatal("invalid current credentials created a pending device rotation")
	}

	started, err := mfaService.StartStaffMFADeviceRotation(
		ctx, staffID, sessionHash, password, currentCode,
	)
	if err != nil {
		t.Fatalf("start self-service device rotation: %v", err)
	}
	if started.RotationID <= 0 || started.TOTPSecret == "" ||
		!strings.HasPrefix(started.TOTPUri, "otpauth://totp/") ||
		!started.ExpiresAt.After(time.Now()) ||
		started.ExpiresAt.After(time.Now().Add(11*time.Minute)) {
		t.Fatalf("invalid device rotation challenge: %+v", started)
	}

	var currentCiphertext []byte
	if err := pool.QueryRow(ctx, "SELECT mfa_secret_ciphertext FROM staff_accounts WHERE id = $1", staffID).Scan(&currentCiphertext); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(currentCiphertext, oldCiphertext) {
		t.Fatal("starting rotation replaced the active TOTP seed before new-device confirmation")
	}
	status, err := mfaService.GetStaffMFAStatus(ctx, staffID)
	if err != nil {
		t.Fatalf("read MFA status during rotation: %v", err)
	}
	if !status.Enabled || !status.DeviceConnected || !status.DeviceRotationPending ||
		status.DeviceRotationID == nil || *status.DeviceRotationID != started.RotationID ||
		status.RecoveryCodesRemaining != 1 {
		t.Fatalf("unexpected status during pending rotation: %+v", status)
	}
	serialized, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"totp_secret", "pending_secret_ciphertext", "code_hash", oldSecret, oldRecoveryCode} {
		if bytes.Contains(serialized, []byte(forbidden)) {
			t.Fatalf("MFA status serialized secret material %q", forbidden)
		}
	}

	newRawSecret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(started.TOTPSecret)
	if err != nil {
		t.Fatalf("decode new TOTP secret: %v", err)
	}
	newCode := repositoryTestTOTPCode(newRawSecret, currentCounter)
	wrongCode := "000000"
	if wrongCode == newCode {
		wrongCode = "999999"
	}
	if _, err := mfaService.CompleteStaffMFADeviceRotation(ctx, staffID, started.RotationID, sessionHash, wrongCode); !errors.Is(err, service.ErrInvalidMFACode) {
		t.Fatalf("wrong new-device TOTP error = %v, want invalid MFA code", err)
	}
	if err := pool.QueryRow(ctx, "SELECT mfa_secret_ciphertext FROM staff_accounts WHERE id = $1", staffID).Scan(&currentCiphertext); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(currentCiphertext, oldCiphertext) {
		t.Fatal("wrong new-device code changed the active TOTP seed")
	}
	var oldRecoveryCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_recovery_codes WHERE staff_id = $1", staffID).Scan(&oldRecoveryCount); err != nil {
		t.Fatal(err)
	}
	if oldRecoveryCount != 1 {
		t.Fatalf("recovery codes changed before new-device confirmation: count=%d, want 1", oldRecoveryCount)
	}

	newRecoveryCodes, err := mfaService.CompleteStaffMFADeviceRotation(
		ctx, staffID, started.RotationID, sessionHash, newCode,
	)
	if err != nil {
		t.Fatalf("complete device rotation with valid new TOTP: %v", err)
	}
	if len(newRecoveryCodes) != 10 {
		t.Fatalf("new recovery codes = %d, want 10", len(newRecoveryCodes))
	}
	if err := pool.QueryRow(ctx, "SELECT mfa_secret_ciphertext FROM staff_accounts WHERE id = $1", staffID).Scan(&currentCiphertext); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(currentCiphertext, oldCiphertext) {
		t.Fatal("old TOTP secret remains active after successful device rotation")
	}
	newCiphertext, err := repo.GetMFASecretCiphertext(ctx, staffID)
	if err != nil || len(newCiphertext) < 48 {
		t.Fatalf("new active TOTP ciphertext is unavailable: len=%d err=%v", len(newCiphertext), err)
	}
	var recoveryCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_recovery_codes WHERE staff_id = $1", staffID).Scan(&recoveryCount); err != nil {
		t.Fatal(err)
	}
	if recoveryCount != 10 {
		t.Fatalf("new recovery hashes = %d, want 10", recoveryCount)
	}
	var oldRecoveryStillExists bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM staff_mfa_recovery_codes
			WHERE staff_id = $1 AND code_hash = $2
		)
	`, staffID, oldRecoveryHash[:]).Scan(&oldRecoveryStillExists); err != nil {
		t.Fatal(err)
	}
	if oldRecoveryStillExists {
		t.Fatal("old recovery code hash was not deleted")
	}
	for _, code := range newRecoveryCodes {
		normalized := strings.ToUpper(strings.ReplaceAll(code, "-", ""))
		digest := sha256.Sum256([]byte(normalized))
		var exists bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM staff_mfa_recovery_codes
				WHERE staff_id = $1 AND code_hash = $2
			)
		`, staffID, digest[:]).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Fatal("a returned recovery code has no matching stored hash")
		}
	}
	var currentSessionActive, otherSessionActive bool
	if err := pool.QueryRow(ctx, "SELECT revoked_at IS NULL FROM staff_sessions WHERE staff_id = $1 AND token_hash = $2", staffID, sessionHash[:]).Scan(&currentSessionActive); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT revoked_at IS NULL FROM staff_sessions WHERE staff_id = $1 AND token_hash = $2", staffID, otherSessionHash[:]).Scan(&otherSessionActive); err != nil {
		t.Fatal(err)
	}
	if !currentSessionActive || otherSessionActive {
		t.Fatalf("sessions after rotation: current_active=%v other_active=%v", currentSessionActive, otherSessionActive)
	}
	var pendingCiphertextIsNull bool
	if err := pool.QueryRow(ctx, `
		SELECT pending_secret_ciphertext IS NULL
		FROM staff_mfa_device_rotations WHERE id = $1
	`, started.RotationID).Scan(&pendingCiphertextIsNull); err != nil {
		t.Fatal(err)
	}
	if !pendingCiphertextIsNull {
		t.Fatal("completed rotation retained the old pending encrypted secret")
	}

	var startAudit, completeAudit int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE action = 'staff.mfa.device_rotation.started'),
		       count(*) FILTER (WHERE action = 'staff.mfa.device_rotation.completed')
		FROM audit_events
		WHERE actor_staff_id = $1 AND entity_type = 'staff_account' AND entity_id = $1
	`, staffID).Scan(&startAudit, &completeAudit); err != nil {
		t.Fatal(err)
	}
	if startAudit != 1 || completeAudit != 1 {
		t.Fatalf("device rotation audit start/complete = %d/%d, want 1/1", startAudit, completeAudit)
	}
	var auditDetails string
	if err := pool.QueryRow(ctx, `
		SELECT string_agg(details::text, ' ')
		FROM audit_events
		WHERE actor_staff_id = $1 AND action IN (
			'staff.mfa.device_rotation.started', 'staff.mfa.device_rotation.completed'
		)
	`, staffID).Scan(&auditDetails); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{oldSecret, started.TOTPSecret, oldRecoveryCode, newRecoveryCodes[0]} {
		if strings.Contains(auditDetails, secret) {
			t.Fatal("MFA audit record contains secret material")
		}
	}

	status, err = mfaService.GetStaffMFAStatus(ctx, staffID)
	if err != nil {
		t.Fatal(err)
	}
	if status.DeviceRotationPending || status.RecoveryCodesRemaining != 10 ||
		status.ConfiguredAt == nil || status.RecoveryCodesLastRotatedAt == nil {
		t.Fatalf("status after completed rotation is incomplete: %+v", status)
	}

	// A newly issued recovery code is single-use, and replaying its hash fails.
	newRecoveryHash := sha256.Sum256([]byte(strings.ToUpper(strings.ReplaceAll(newRecoveryCodes[0], "-", ""))))
	challengeA := sha256.Sum256([]byte("rotation-recovery-consume-a-" + suffix))
	challengeB := sha256.Sum256([]byte("rotation-recovery-consume-b-" + suffix))
	var authVersion int64
	if err := pool.QueryRow(ctx, "SELECT auth_version FROM staff_accounts WHERE id = $1", staffID).Scan(&authVersion); err != nil {
		t.Fatalf("получить текущую версию учётной записи после ротации MFA: %v", err)
	}
	for _, challengeHash := range [][32]byte{challengeA, challengeB} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO staff_mfa_challenges (token_hash, staff_id, auth_version, challenge_type, expires_at)
			VALUES ($1, $2, $3, 'login', now() + INTERVAL '2 minutes')
		`, challengeHash[:], staffID, authVersion); err != nil {
			t.Fatal(err)
		}
	}
	makeSession := func(label string) domain.StaffSession {
		return domain.StaffSession{
			StaffID:       staffID,
			TokenHash:     sha256.Sum256([]byte("rotation-recovery-session-" + suffix + label)),
			CSRFTokenHash: sha256.Sum256([]byte("rotation-recovery-csrf-" + suffix + label)),
			ExpiresAt:     time.Now().Add(time.Hour),
		}
	}
	firstUse := makeSession("first")
	if err := repo.CompleteMFALogin(ctx, challengeA, staffID, nil, &newRecoveryHash, firstUse); err != nil {
		t.Fatalf("first use of newly issued recovery code: %v", err)
	}
	replayUse := makeSession("replay")
	if err := repo.CompleteMFALogin(ctx, challengeB, staffID, nil, &newRecoveryHash, replayUse); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second use of recovery code error = %v, want ErrNotFound", err)
	}
}

func TestStaffMFADeviceRotationExpiresAndCanBeCancelledWithAudit(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	staffID := createMFAResetStaff(t, ctx, pool, "MFA rotation expiry", "mfa-expiry-"+suffix+"@example.test", "", true)
	sessionHash := createMFAResetSession(t, ctx, pool, staffID, "mfa-expiry-"+suffix, time.Now().Add(time.Hour), true, false)
	cleanupMFAResetStaff(t, pool, staffID)
	key := bytes.Repeat([]byte{0x31}, 32)
	pendingSecret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("abcdefghijklmnopqrst"))
	pendingCiphertext := encryptMFAResetTestSecret(t, key, pendingSecret)
	repo := NewStaffAuthRepository(pool)

	rotationID, err := repo.StartStaffMFADeviceRotation(ctx, staffID, sessionHash, 101, pendingCiphertext, time.Now().Add(10*time.Minute))
	if err != nil {
		t.Fatalf("start rotation: %v", err)
	}
	if _, err := repo.StartStaffMFADeviceRotation(ctx, staffID, sessionHash, 102, pendingCiphertext, time.Now().Add(10*time.Minute)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second concurrent pending rotation error = %v, want conflict", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE staff_mfa_device_rotations
		SET created_at = now() - INTERVAL '11 minutes',
		    expires_at = now() - INTERVAL '1 second'
		WHERE id = $1
	`, rotationID); err != nil {
		t.Fatal(err)
	}
	status, err := repo.GetStaffMFAStatus(ctx, staffID)
	if err != nil {
		t.Fatal(err)
	}
	if status.DeviceRotationPending || status.DeviceRotationID != nil {
		t.Fatalf("expired rotation must not be reported as pending: %+v", status)
	}

	var rotationStatus string
	var secretCleared bool
	if err := pool.QueryRow(ctx, `
		SELECT status, pending_secret_ciphertext IS NULL
		FROM staff_mfa_device_rotations WHERE id = $1
	`, rotationID).Scan(&rotationStatus, &secretCleared); err != nil {
		t.Fatal(err)
	}
	if rotationStatus != "pending" || secretCleared {
		t.Fatalf("read-only status lookup mutated expired rotation: status=%q secretCleared=%v",
			rotationStatus, secretCleared)
	}
	var expiredAudit int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE actor_staff_id = $1 AND action = 'staff.mfa.device_rotation.expired'
		  AND entity_type = 'staff_account' AND entity_id = $1
	`, staffID).Scan(&expiredAudit); err != nil {
		t.Fatal(err)
	}
	if expiredAudit != 0 {
		t.Fatalf("read-only status lookup emitted %d expiry audit events, want 0", expiredAudit)
	}

	secondID, err := repo.StartStaffMFADeviceRotation(ctx, staffID, sessionHash, 102, pendingCiphertext, time.Now().Add(10*time.Minute))
	if err != nil {
		t.Fatalf("start replacement after expiry: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT status, pending_secret_ciphertext IS NULL
		FROM staff_mfa_device_rotations WHERE id = $1
	`, rotationID).Scan(&rotationStatus, &secretCleared); err != nil {
		t.Fatal(err)
	}
	if rotationStatus != "expired" || !secretCleared {
		t.Fatalf("explicit rotation start must expire and clear the old pending secret: status=%q secretCleared=%v",
			rotationStatus, secretCleared)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE actor_staff_id = $1 AND action = 'staff.mfa.device_rotation.expired'
		  AND entity_type = 'staff_account' AND entity_id = $1
	`, staffID).Scan(&expiredAudit); err != nil {
		t.Fatal(err)
	}
	if expiredAudit != 1 {
		t.Fatalf("expiry audit count after state-changing request = %d, want 1", expiredAudit)
	}
	if err := repo.CancelStaffMFADeviceRotation(ctx, staffID, secondID, sessionHash); err != nil {
		t.Fatalf("cancel pending replacement: %v", err)
	}
	var cancelled bool
	if err := pool.QueryRow(ctx, `
		SELECT status = 'cancelled', pending_secret_ciphertext IS NULL
		FROM staff_mfa_device_rotations WHERE id = $1
	`, secondID).Scan(&cancelled, &secretCleared); err != nil {
		t.Fatal(err)
	}
	if !cancelled || !secretCleared {
		t.Fatalf("cancelled rotation status/secret clear = %v/%v", cancelled, secretCleared)
	}
	var cancelAudit int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE actor_staff_id = $1 AND action = 'staff.mfa.device_rotation.cancelled'
		  AND entity_type = 'staff_account' AND entity_id = $1
	`, staffID).Scan(&cancelAudit); err != nil {
		t.Fatal(err)
	}
	if cancelAudit != 1 {
		t.Fatalf("cancellation audit count = %d, want 1", cancelAudit)
	}
}

func TestConcurrentStaffMFARecoveryCodeRotationsOnlyCommitOnce(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	staffID := createMFAResetStaff(t, ctx, pool, "MFA concurrent recovery rotation", "mfa-parallel-recovery-"+suffix+"@example.test", "", true)
	sessionHash := createMFAResetSession(t, ctx, pool, staffID, "mfa-parallel-recovery-"+suffix, time.Now().Add(time.Hour), true, false)
	cleanupMFAResetStaff(t, pool, staffID)
	repo := NewStaffAuthRepository(pool)

	makeHashes := func(seed byte) [][32]byte {
		hashes := make([][32]byte, 10)
		for i := range hashes {
			hashes[i][0] = seed
			hashes[i][1] = byte(i + 1)
			hashes[i][31] = 0x7f
		}
		return hashes
	}
	hashesA, hashesB := makeHashes(0x41), makeHashes(0x42)
	type result struct{ err error }
	results := make(chan result, 2)
	go func() {
		results <- result{err: repo.RotateStaffMFARecoveryCodes(ctx, staffID, 300, sessionHash, hashesA)}
	}()
	go func() {
		results <- result{err: repo.RotateStaffMFARecoveryCodes(ctx, staffID, 300, sessionHash, hashesB)}
	}()

	successes := 0
	for i := 0; i < 2; i++ {
		got := <-results
		if got.err == nil {
			successes++
		} else if !errors.Is(got.err, ErrNotFound) {
			t.Fatalf("parallel recovery rotation error = %v, want success or ErrNotFound", got.err)
		}
	}
	if successes != 1 {
		t.Fatalf("parallel successful recovery rotations = %d, want exactly 1", successes)
	}
	var storedCount, auditCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_recovery_codes WHERE staff_id = $1", staffID).Scan(&storedCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE actor_staff_id = $1 AND action = 'staff.mfa.recovery_codes.rotated'
		  AND entity_type = 'staff_account' AND entity_id = $1
	`, staffID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if storedCount != 10 || auditCount != 1 {
		t.Fatalf("stored recovery hashes/audit events = %d/%d, want 10/1", storedCount, auditCount)
	}
}

func TestConcurrentStaffMFADeviceRotationCompletionOnlyCommitsOnce(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	password := "Correct horse battery staple for concurrent MFA rotation"
	passwordHash, err := appauth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	email := "mfa-parallel-rotation-" + suffix + "@example.test"
	staffID := createMFAResetStaff(t, ctx, pool, "Parallel MFA rotation", email, passwordHash, true)
	sessionHash := createMFAResetSession(t, ctx, pool, staffID, "parallel-rotation-"+suffix, time.Now().Add(time.Hour), true, false)
	cleanupMFAResetStaff(t, pool, staffID)

	key := bytes.Repeat([]byte{0x52}, 32)
	oldRawSecret := []byte("abcdefghijklmnopqrst")
	oldSecret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(oldRawSecret)
	oldCiphertext := encryptMFAResetTestSecret(t, key, oldSecret)
	if _, err := pool.Exec(ctx, "UPDATE staff_accounts SET mfa_secret_ciphertext = $2 WHERE id = $1", staffID, oldCiphertext); err != nil {
		t.Fatal(err)
	}
	repo := NewStaffAuthRepository(pool)
	mfaService, err := service.NewStaffAuthServiceWithMFA(repo, key)
	if err != nil {
		t.Fatal(err)
	}
	counter := time.Now().Unix() / 30
	started, err := mfaService.StartStaffMFADeviceRotation(
		ctx, staffID, sessionHash, password, repositoryTestTOTPCode(oldRawSecret, counter),
	)
	if err != nil {
		t.Fatalf("start device rotation: %v", err)
	}
	newRawSecret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(started.TOTPSecret)
	if err != nil {
		t.Fatal(err)
	}
	newCode := repositoryTestTOTPCode(newRawSecret, counter)
	type result struct {
		codes []string
		err   error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			codes, err := mfaService.CompleteStaffMFADeviceRotation(
				ctx, staffID, started.RotationID, sessionHash, newCode,
			)
			results <- result{codes: codes, err: err}
		}()
	}
	successes := 0
	for i := 0; i < 2; i++ {
		got := <-results
		if got.err == nil {
			successes++
			if len(got.codes) != 10 {
				t.Fatalf("successful completion returned %d recovery codes, want 10", len(got.codes))
			}
		} else if !errors.Is(got.err, service.ErrInvalidMFACode) {
			t.Fatalf("parallel completion error = %v, want success or invalid MFA code", got.err)
		}
	}
	if successes != 1 {
		t.Fatalf("parallel successful device rotations = %d, want exactly 1", successes)
	}
	var recoveryCount, auditCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM staff_mfa_recovery_codes WHERE staff_id = $1", staffID).Scan(&recoveryCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE actor_staff_id = $1 AND action = 'staff.mfa.device_rotation.completed'
		  AND entity_type = 'staff_account' AND entity_id = $1
	`, staffID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if recoveryCount != 10 || auditCount != 1 {
		t.Fatalf("recovery hashes/audit after parallel completion = %d/%d, want 10/1", recoveryCount, auditCount)
	}
}
