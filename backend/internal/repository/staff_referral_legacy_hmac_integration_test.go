package repository

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestLegacyReferralLinkBackfillStoresHMACAndPreservesCompatibility(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var staffID, studentID, roleID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, account_status)
		VALUES ('Legacy referral HMAC curator', $1, 'active')
		RETURNING id
	`, "legacy-referral-hmac-"+suffix+"@example.test").Scan(&staffID); err != nil {
		t.Fatalf("create curator account: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'curator'").Scan(&roleID); err != nil {
		t.Fatalf("load curator role: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id) VALUES ($1, $2)
	`, staffID, roleID); err != nil {
		t.Fatalf("assign curator role: %v", err)
	}

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		t.Fatalf("generate legacy test token: %v", err)
	}
	legacyCode := "c_" + base64.RawURLEncoding.EncodeToString(tokenBytes)
	newChoiceBytes := make([]byte, 31)
	newCuratorOnlyBytes := make([]byte, 31)
	if _, err := rand.Read(newChoiceBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(newCuratorOnlyBytes); err != nil {
		t.Fatal(err)
	}
	currentCode := "c_" + hex.EncodeToString(newChoiceBytes)
	curatorOnlyCode := "k_" + hex.EncodeToString(newCuratorOnlyBytes)
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_referral_codes (staff_id, code, curator_only_code, legacy_code)
		VALUES ($1, $2, $3, $4)
	`, staffID, currentCode, curatorOnlyCode, legacyCode); err != nil {
		t.Fatalf("create legacy referral record: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		INSERT INTO students (telegram_id, display_name)
		VALUES ($1, 'Legacy referral compatibility student')
		RETURNING id
	`, time.Now().UnixNano()).Scan(&studentID); err != nil {
		t.Fatalf("create referral student: %v", err)
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, `
			DELETE FROM conversation_message_deliveries
			WHERE message_id IN (
				SELECT message.id FROM conversation_messages message
				JOIN conversations conversation ON conversation.id = message.conversation_id
				WHERE conversation.student_id = $1
			)
		`, studentID)
		_, _ = pool.Exec(cleanupCtx, `
			DELETE FROM conversation_message_reads
			WHERE conversation_id IN (SELECT id FROM conversations WHERE student_id = $1)
		`, studentID)
		_, _ = pool.Exec(cleanupCtx, `
			DELETE FROM conversation_response_waits
			WHERE conversation_id IN (SELECT id FROM conversations WHERE student_id = $1)
		`, studentID)
		_, _ = pool.Exec(cleanupCtx, `
			DELETE FROM conversation_messages
			WHERE conversation_id IN (SELECT id FROM conversations WHERE student_id = $1)
		`, studentID)
		_, _ = pool.Exec(cleanupCtx, `
			DELETE FROM conversation_participants
			WHERE conversation_id IN (SELECT id FROM conversations WHERE student_id = $1)
		`, studentID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM conversations WHERE student_id = $1", studentID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM student_curator_assignments WHERE student_id = $1", studentID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM students WHERE id = $1", studentID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_referral_codes WHERE staff_id = $1", staffID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id = $1", staffID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", staffID)
	})

	hmacKey := make([]byte, 32)
	if _, err := rand.Read(hmacKey); err != nil {
		t.Fatalf("generate HMAC key: %v", err)
	}
	repository, err := NewStaffManagementRepositoryWithReferralHMACKey(pool, hmacKey)
	if err != nil {
		t.Fatalf("construct referral repository with HMAC key: %v", err)
	}
	if err := repository.BackfillLegacyReferralCodes(ctx); err != nil {
		t.Fatalf("backfill legacy referral codes: %v", err)
	}
	// The conversion is safe to repeat after process restart.
	if err := repository.BackfillLegacyReferralCodes(ctx); err != nil {
		t.Fatalf("repeat legacy referral HMAC backfill: %v", err)
	}

	var storedLegacy pgtype.Text
	var storedDigest []byte
	if err := pool.QueryRow(ctx, `
		SELECT legacy_code, legacy_code_hmac
		FROM staff_referral_codes WHERE staff_id = $1
	`, staffID).Scan(&storedLegacy, &storedDigest); err != nil {
		t.Fatalf("read migrated legacy referral token: %v", err)
	}
	if storedLegacy.Valid || len(storedDigest) != sha256.Size {
		t.Fatalf("plaintext legacy code was not removed or digest is invalid: plaintext_present=%v digest_bytes=%d",
			storedLegacy.Valid, len(storedDigest))
	}
	mac := hmac.New(sha256.New, hmacKey)
	_, _ = mac.Write([]byte(legacyCode))
	if !hmac.Equal(storedDigest, mac.Sum(nil)) {
		t.Fatal("stored legacy referral digest does not match HMAC-SHA256 of the original bearer code")
	}

	referrals := service.NewStaffReferralService(repository)
	result, err := referrals.AssignStudentByReferral(ctx, studentID, legacyCode)
	if err != nil || !result.Assigned || result.CuratorStaffID != staffID || result.CourseModePolicy != "choice" {
		t.Fatalf("old Telegram link stopped working after plaintext removal: result=%+v err=%v", result, err)
	}
	repeated, err := referrals.AssignStudentByReferral(ctx, studentID, legacyCode)
	if err != nil || !repeated.AlreadyAssigned || repeated.CuratorStaffID != staffID {
		t.Fatalf("replayed legacy Telegram link should remain idempotent: result=%+v err=%v", repeated, err)
	}

	wrongKey := make([]byte, 32)
	if _, err := rand.Read(wrongKey); err != nil {
		t.Fatal(err)
	}
	wrongKeyRepository, err := NewStaffManagementRepositoryWithReferralHMACKey(pool, wrongKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.NewStaffReferralService(wrongKeyRepository).AssignStudentByReferral(ctx, studentID, legacyCode); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("legacy link must not validate under a different HMAC key: %v", err)
	}

	wrongCode := "c_" + strings.Repeat("Z", 43)
	if _, err := referrals.AssignStudentByReferral(ctx, studentID, wrongCode); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown legacy token should not match the stored HMAC: %v", err)
	}
}
