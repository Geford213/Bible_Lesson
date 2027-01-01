package service

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type idempotentStaffProvisionStoreStub struct {
	StaffAuthStore
	staffID int64
	actorID int64
	keyHash []byte
	fingerprint []byte
	credentialHash []byte
	temporaryPasswordDigest []byte
	activationKeyHash []byte
	activationCalls int
	commits int
	lostResponseOnce bool
}

func (s *idempotentStaffProvisionStoreStub) ProvisionStaffAccountWithIdempotencyKey(
	_ context.Context, actorID int64, _, _, _ string, keyHash, fingerprint []byte, _ string, credentialHash, temporaryPasswordDigest []byte,
) (int64, error) {
	if len(s.keyHash) != 0 {
		if s.actorID != actorID || !reflect.DeepEqual(s.keyHash, keyHash) ||
			!reflect.DeepEqual(s.fingerprint, fingerprint) ||
			!reflect.DeepEqual(s.temporaryPasswordDigest, temporaryPasswordDigest) {
			return 0, domain.ErrConflict
		}
		return s.staffID, nil
	}
	s.actorID = actorID
	s.keyHash = append([]byte(nil), keyHash...)
	s.fingerprint = append([]byte(nil), fingerprint...)
	s.credentialHash = append([]byte(nil), credentialHash...)
	s.temporaryPasswordDigest = append([]byte(nil), temporaryPasswordDigest...)
	s.staffID = 81
	s.commits++
	if s.lostResponseOnce {
		s.lostResponseOnce = false
		return 0, errors.New("simulated lost Auth provisioning response")
	}
	return s.staffID, nil
}



func (s *idempotentStaffProvisionStoreStub) ActivateStaffAccountForProvisioning(
	_ context.Context, actorID, targetID int64, keyHash []byte,
) (bool, error) {
	s.activationCalls++
	if actorID != s.actorID || targetID != s.staffID || !reflect.DeepEqual(s.keyHash, keyHash) {
		return false, domain.ErrConflict
	}
	s.activationKeyHash = append([]byte(nil), keyHash...)
	return true, nil
}

func TestProvisionStaffAccountWithIdempotencyKeyReplaysSameTemporaryPassword(t *testing.T) {
	store := &idempotentStaffProvisionStoreStub{}
	keyMaterial := []byte("0123456789abcdef0123456789abcdef")
	svc := &StaffAuthService{store: store, mfaEncryptionKey: keyMaterial}
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	first, err := svc.ProvisionStaffAccountWithIdempotencyKey(context.Background(), 7, "Curator", "curator@example.com", "curator", key)
	if err != nil {
		t.Fatalf("first provision: %v", err)
	}
	second, err := svc.ProvisionStaffAccountWithIdempotencyKey(context.Background(), 7, "Curator", "curator@example.com", "curator", key)
	if err != nil {
		t.Fatalf("replayed provision: %v", err)
	}
	if first.StaffID != second.StaffID || first.TemporaryPassword != second.TemporaryPassword {
		t.Fatalf("replay changed provision result: first=%+v second=%+v", first, second)
	}
	if store.commits != 1 {
		t.Fatalf("underlying account was created %d times, want once", store.commits)
	}
	if len(first.TemporaryPassword) < 40 {
		t.Fatalf("derived temporary password is too short: %d", len(first.TemporaryPassword))
	}
}

func TestProvisionStaffAccountWithIdempotencyKeyRejectsPayloadReuse(t *testing.T) {
	store := &idempotentStaffProvisionStoreStub{}
	svc := &StaffAuthService{store: store, mfaEncryptionKey: []byte("0123456789abcdef0123456789abcdef")}
	key := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := svc.ProvisionStaffAccountWithIdempotencyKey(context.Background(), 7, "Curator", "curator@example.com", "curator", key); err != nil {
		t.Fatalf("first provision: %v", err)
	}
	if _, err := svc.ProvisionStaffAccountWithIdempotencyKey(context.Background(), 7, "Curator", "curator@example.com", "administrator", key); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("reusing key with a different role error = %v, want conflict", err)
	}
}

func TestProvisionStaffAccountWithIdempotencyKeyRequiresStableServerSecret(t *testing.T) {
	store := &idempotentStaffProvisionStoreStub{}
	svc := &StaffAuthService{store: store}
	key := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := svc.ProvisionStaffAccountWithIdempotencyKey(context.Background(), 7, "Curator", "curator@example.com", "curator", key); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("provision without configured secret error = %v, want invalid state", err)
	}
	if store.commits != 0 {
		t.Fatal("provisioning reached the store without a server secret")
	}
}


func TestProvisionStaffAccountWithIdempotencyKeyRejectsSecretRotation(t *testing.T) {
	store := &idempotentStaffProvisionStoreStub{}
	key := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	firstService := &StaffAuthService{
		store: store,
		mfaEncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
	}
	if _, err := firstService.ProvisionStaffAccountWithIdempotencyKey(
		context.Background(), 7, "Curator", "curator@example.com", "curator", key,
	); err != nil {
		t.Fatalf("first provision: %v", err)
	}

	rotatedService := &StaffAuthService{
		store: store,
		mfaEncryptionKey: []byte("abcdef0123456789abcdef0123456789"),
	}
	if _, err := rotatedService.ProvisionStaffAccountWithIdempotencyKey(
		context.Background(), 7, "Curator", "curator@example.com", "curator", key,
	); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("replay after server secret rotation error = %v, want conflict", err)
	}
	if store.commits != 1 {
		t.Fatalf("secret rotation created another account: commits=%d", store.commits)
	}
}


func TestProvisionAndActivationUseTheSameIdempotencyDigest(t *testing.T) {
	store := &idempotentStaffProvisionStoreStub{}
	svc := &StaffAuthService{
		store: store,
		mfaEncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
	}
	key := "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	created, err := svc.ProvisionStaffAccountWithIdempotencyKey(
		context.Background(), 7, "Curator", "curator@example.com", "curator", key,
	)
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	completed, err := svc.ActivateStaffAccountForProvisioning(context.Background(), 7, created.StaffID, key)
	if err != nil || !completed {
		t.Fatalf("activate: completed=%v err=%v", completed, err)
	}
	if !reflect.DeepEqual(store.keyHash, store.activationKeyHash) || store.activationCalls != 1 {
		t.Fatalf("provision and activation keys differ: provision=%x activation=%x calls=%d",
			store.keyHash, store.activationKeyHash, store.activationCalls)
	}
}


type passwordResetIdempotencyStoreStub struct {
	StaffAuthStore
	keyHash, fingerprint, credentialDigest, temporaryPasswordDigest []byte
	actorID, targetID int64
	commits int
}

func (s *passwordResetIdempotencyStoreStub) ResetStaffPasswordWithIdempotencyKey(
	_ context.Context, actorID, targetID int64, _ string, keyHash, fingerprint, credentialDigest, temporaryPasswordDigest []byte,
) error {
	if s.commits > 0 {
		if s.actorID != actorID || s.targetID != targetID ||
			!reflect.DeepEqual(s.keyHash, keyHash) ||
			!reflect.DeepEqual(s.fingerprint, fingerprint) ||
			!reflect.DeepEqual(s.temporaryPasswordDigest, temporaryPasswordDigest) {
			return domain.ErrConflict
		}
		return nil
	}
	s.actorID, s.targetID = actorID, targetID
	s.keyHash = append([]byte(nil), keyHash...)
	s.fingerprint = append([]byte(nil), fingerprint...)
	s.credentialDigest = append([]byte(nil), credentialDigest...)
	s.temporaryPasswordDigest = append([]byte(nil), temporaryPasswordDigest...)
	s.commits++
	return nil
}

func TestResetStaffPasswordWithIdempotencyKeyReplaysSameTemporaryPassword(t *testing.T) {
	store := &passwordResetIdempotencyStoreStub{}
	secret := []byte("0123456789abcdef0123456789abcdef")
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	firstService := &StaffAuthService{store: store, mfaEncryptionKey: secret}
	first, err := firstService.ResetStaffPasswordWithIdempotencyKey(context.Background(), 7, 81, key)
	if err != nil { t.Fatalf("first reset: %v", err) }
	// A new service instance simulates a process restart after Auth committed
	// but the HTTP response was lost.
	restartedService := &StaffAuthService{store: store, mfaEncryptionKey: append([]byte(nil), secret...)}
	second, err := restartedService.ResetStaffPasswordWithIdempotencyKey(context.Background(), 7, 81, key)
	if err != nil { t.Fatalf("replayed reset: %v", err) }
	if first != second { t.Fatal("replayed reset returned a different temporary password") }
	if store.commits != 1 { t.Fatalf("password reset committed %d times, want once", store.commits) }
	if len(first) < 40 { t.Fatalf("derived temporary password too short: %d", len(first)) }
}

func TestResetStaffPasswordWithIdempotencyKeyRejectsDifferentActorOrTarget(t *testing.T) {
	store := &passwordResetIdempotencyStoreStub{}
	svc := &StaffAuthService{store: store, mfaEncryptionKey: []byte("0123456789abcdef0123456789abcdef")}
	key := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := svc.ResetStaffPasswordWithIdempotencyKey(context.Background(), 7, 81, key); err != nil {
		t.Fatalf("first reset: %v", err)
	}
	if _, err := svc.ResetStaffPasswordWithIdempotencyKey(context.Background(), 8, 81, key); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("reusing key for another actor returned %v, want conflict", err)
	}
	if store.commits != 1 { t.Fatalf("different actor caused %d commits, want one", store.commits) }
}

func TestResetStaffPasswordWithIdempotencyKeyRequiresStableSecret(t *testing.T) {
	store := &passwordResetIdempotencyStoreStub{}
	svc := &StaffAuthService{store: store}
	key := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := svc.ResetStaffPasswordWithIdempotencyKey(context.Background(), 7, 81, key); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("reset without stable secret returned %v", err)
	}
	if store.commits != 0 { t.Fatal("reset reached store without stable server secret") }
}
