package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/mail"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type StaffAccountProvision struct {
	StaffID int64
	TemporaryPassword string
}

type staffAccountProvisionStore interface {
	ProvisionStaffAccount(context.Context, string, string, string) (int64, error)
}

type staffBootstrapStore interface {
	BootstrapAdministrator(context.Context, string, string) (domain.StaffAuthorizationSnapshot, bool, error)
}

type StaffAdministratorBootstrap struct {
	Initialized bool
	Created     bool
	Snapshot    domain.StaffAuthorizationSnapshot
}


type staffPasswordResetStore interface {
	ResetStaffPassword(context.Context, int64, int64, string) error
}
type staffPasswordResetIdempotencyStore interface {
	ResetStaffPasswordWithIdempotencyKey(context.Context, int64, int64, string, []byte, []byte, []byte, []byte) error
}

type staffAccountStatusStore interface {
	SetStaffAccountStatus(context.Context, int64, int64, string) error
}

type staffAdminMFAResetStore interface {
	ResetStaffMFAByAdmin(context.Context, int64, int64, [32]byte, int64, string, string) error
}

func temporaryStaffPassword() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate temporary staff password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}


// ProvisionStaffAccountWithIdempotencyKey is the replay-safe onboarding command.
// The temporary password is deterministically derived from a server secret and
// the caller's idempotency key; only its salted password hash is persisted.
func (s *StaffAuthService) ProvisionStaffAccountWithIdempotencyKey(
	ctx context.Context,
	actorID int64,
	displayName, email, roleCode, idempotencyKey string,
) (StaffAccountProvision, error) {
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	roleCode = strings.TrimSpace(roleCode)
	idempotencyKey = strings.ToLower(strings.TrimSpace(idempotencyKey))
	address, parseErr := mail.ParseAddress(email)
	if s == nil || s.store == nil || actorID <= 0 ||
		displayName == "" || len(displayName) > 200 ||
		parseErr != nil || address.Address != email || len(email) > 254 ||
		(roleCode != "administrator" && roleCode != "curator") ||
		len(idempotencyKey) != 64 {
		return StaffAccountProvision{}, domain.ErrInvalidInput
	}
	keyBytes, err := hex.DecodeString(idempotencyKey)
	if err != nil || len(keyBytes) != 32 {
		return StaffAccountProvision{}, domain.ErrInvalidInput
	}
	if len(s.mfaEncryptionKey) != 32 {
		return StaffAccountProvision{}, domain.ErrInvalidState
	}
	store, ok := s.store.(interface {
		ProvisionStaffAccountWithIdempotencyKey(
			context.Context, int64, string, string, string, []byte, []byte, string, []byte, []byte,
		) (int64, error)
	})
	if !ok {
		return StaffAccountProvision{}, domain.ErrInvalidState
	}

	fingerprintInput, err := json.Marshal(struct {
		Version     int    `json:"version"`
		ActorID     int64  `json:"actor_id"`
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
		RoleCode    string `json:"role_code"`
	}{1, actorID, displayName, email, roleCode})
	if err != nil {
		return StaffAccountProvision{}, fmt.Errorf("encode staff provisioning request fingerprint: %w", err)
	}
	fingerprint := sha256.Sum256(fingerprintInput)
	keyHash := sha256.Sum256(append([]byte("tele-arch/auth/staff-provision-key/v1:"), keyBytes...))

	mac := hmac.New(sha256.New, s.mfaEncryptionKey)
	_, _ = mac.Write([]byte("tele-arch/auth/staff-provision-password/v1\x00"))
	_, _ = mac.Write(keyBytes)
	_, _ = mac.Write(fingerprint[:])
	temporary := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	passwordHash, err := auth.HashPassword(temporary)
	if err != nil {
		return StaffAccountProvision{}, fmt.Errorf("hash initial staff password: %w", err)
	}
	credentialHash := sha256.Sum256([]byte(passwordHash))
	temporaryPasswordDigest := sha256.Sum256([]byte(temporary))
	staffID, err := store.ProvisionStaffAccountWithIdempotencyKey(
		ctx, actorID, displayName, email, roleCode, keyHash[:], fingerprint[:], passwordHash, credentialHash[:], temporaryPasswordDigest[:],
	)
	if err != nil {
		return StaffAccountProvision{}, err
	}
	return StaffAccountProvision{StaffID: staffID, TemporaryPassword: temporary}, nil
}

// ProvisionStaffAccount is the Auth-owned portion of staff onboarding. The new
// row is inactive until User Service atomically assigns its first business role.
func (s *StaffAuthService) ProvisionStaffAccount(ctx context.Context, displayName, email string) (StaffAccountProvision, error) {
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	address, parseErr := mail.ParseAddress(email)
	if s == nil || s.store == nil || displayName == "" || len(displayName) > 200 ||
		parseErr != nil || address.Address != email || len(email) > 254 {
		return StaffAccountProvision{}, domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAccountProvisionStore)
	if !ok {
		return StaffAccountProvision{}, domain.ErrInvalidState
	}
	temporary, err := temporaryStaffPassword()
	if err != nil {
		return StaffAccountProvision{}, err
	}
	passwordHash, err := auth.HashPassword(temporary)
	if err != nil {
		return StaffAccountProvision{}, fmt.Errorf("hash initial staff password: %w", err)
	}
	staffID, err := store.ProvisionStaffAccount(ctx, displayName, email, passwordHash)
	if err != nil {
		return StaffAccountProvision{}, err
	}
	return StaffAccountProvision{StaffID: staffID, TemporaryPassword: temporary}, nil
}

// ResetStaffPassword issues a one-time credential and invalidates every session.
func (s *StaffAuthService) ResetStaffPassword(ctx context.Context, actorID, targetID int64) (string, error) {
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 || actorID == targetID {
		return "", domain.ErrInvalidInput
	}
	store, ok := s.store.(staffPasswordResetStore)
	if !ok {
		return "", domain.ErrInvalidState
	}
	temporary, err := temporaryStaffPassword()
	if err != nil {
		return "", err
	}
	passwordHash, err := auth.HashPassword(temporary)
	if err != nil {
		return "", fmt.Errorf("hash replacement staff password: %w", err)
	}
	if err := store.ResetStaffPassword(ctx, actorID, targetID, passwordHash); err != nil {
		return "", err
	}
	return temporary, nil
}

// ResetStaffPasswordWithIdempotencyKey derives the same one-time password
// for the same administrator/target/key tuple. Auth persists only digests.
func (s *StaffAuthService) ResetStaffPasswordWithIdempotencyKey(
	ctx context.Context, actorID, targetID int64, idempotencyKey string,
) (string, error) {
	idempotencyKey = strings.ToLower(strings.TrimSpace(idempotencyKey))
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 || actorID == targetID || len(idempotencyKey) != 64 {
		return "", domain.ErrInvalidInput
	}
	keyBytes, err := hex.DecodeString(idempotencyKey)
	if err != nil || len(keyBytes) != 32 || len(s.mfaEncryptionKey) != 32 {
		return "", domain.ErrInvalidInput
	}
	store, ok := s.store.(staffPasswordResetIdempotencyStore)
	if !ok { return "", domain.ErrInvalidState }
	fingerprintInput, err := json.Marshal(struct {
		Version int `json:"version"`
		ActorID int64 `json:"actor_id"`
		TargetID int64 `json:"target_id"`
	}{1, actorID, targetID})
	if err != nil { return "", fmt.Errorf("encode password reset fingerprint: %w", err) }
	fingerprint := sha256.Sum256(fingerprintInput)
	keyHash := sha256.Sum256(append([]byte("tele-arch/auth/staff-password-reset-key/v1:"), keyBytes...))
	mac := hmac.New(sha256.New, s.mfaEncryptionKey)
	_, _ = mac.Write([]byte("tele-arch/auth/staff-password-reset-password/v1\x00"))
	_, _ = mac.Write(keyBytes)
	_, _ = mac.Write(fingerprint[:])
	temporary := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	passwordHash, err := auth.HashPassword(temporary)
	if err != nil { return "", fmt.Errorf("hash replacement staff password: %w", err) }
	credentialDigest := sha256.Sum256([]byte(passwordHash))
	temporaryPasswordDigest := sha256.Sum256([]byte(temporary))
	if err := store.ResetStaffPasswordWithIdempotencyKey(ctx, actorID, targetID, passwordHash,
		keyHash[:], fingerprint[:], credentialDigest[:], temporaryPasswordDigest[:]); err != nil {
		return "", err
	}
	return temporary, nil
}

func (s *StaffAuthService) SetStaffAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 || actorID == targetID ||
		(status != "active" && status != "inactive") {
		return domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAccountStatusStore)
	if !ok {
		return domain.ErrInvalidState
	}
	return store.SetStaffAccountStatus(ctx, actorID, targetID, status)
}

// ResetStaffMFAByAdmin verifies the caller's current password and fresh TOTP in
// Auth Service, then executes the audited target reset in the same Auth context.
func (s *StaffAuthService) ResetStaffMFAByAdmin(
	ctx context.Context,
	actorID, targetID int64,
	sessionToken, currentPassword, currentTOTP, confirmationEmail, reason string,
) error {
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 || actorID == targetID || sessionToken == "" {
		return domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAdminMFAResetStore)
	if !ok {
		return domain.ErrInvalidState
	}
	sessionHash := auth.HashToken(sessionToken)
	authVersion, err := s.ReauthenticateForAdminMFASensitiveAction(ctx, actorID, sessionHash, currentPassword, currentTOTP)
	if err != nil {
		return err
	}
	return store.ResetStaffMFAByAdmin(ctx, actorID, targetID, sessionHash, authVersion, confirmationEmail, reason)
}


// BootstrapAdministrator provisions the first administrator from deployment
// configuration. Existing accounts are never promoted and their passwords are
// never replaced; the repository only returns an existing matching admin.
func (s *StaffAuthService) BootstrapAdministrator(
	ctx context.Context,
	email string,
	password string,
) (StaffAdministratorBootstrap, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	address, parseErr := mail.ParseAddress(email)
	if s == nil || s.store == nil || parseErr != nil || address.Address != email || len(email) > 254 {
		return StaffAdministratorBootstrap{}, domain.ErrInvalidInput
	}

	store, ok := s.store.(staffBootstrapStore)
	if !ok {
		return StaffAdministratorBootstrap{}, domain.ErrInvalidState
	}
	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return StaffAdministratorBootstrap{}, domain.ErrInvalidInput
	}
	snapshot, created, err := store.BootstrapAdministrator(ctx, email, passwordHash)
	if err != nil {
		return StaffAdministratorBootstrap{}, err
	}
	if snapshot.StaffID == 0 {
		return StaffAdministratorBootstrap{Initialized: false}, nil
	}
	if snapshot.AccountStatus != "active" || snapshot.AuthorizationRevision <= 0 ||
		!containsBootstrapRole(snapshot.Roles, "administrator") {
		return StaffAdministratorBootstrap{}, domain.ErrInvalidState
	}
	return StaffAdministratorBootstrap{
		Initialized: true,
		Created:     created,
		Snapshot:    snapshot,
	}, nil
}

func containsBootstrapRole(roles []string, want string) bool {
	for _, role := range roles {
		if role == want {
			return true
		}
	}
	return false
}


// ActivateStaffAccountForProvisioning records the create saga's activation
// atomically with Auth status. A replay after a later deactivation is a no-op.
func (s *StaffAuthService) ActivateStaffAccountForProvisioning(
	ctx context.Context,
	actorID, targetID int64,
	idempotencyKey string,
) (bool, error) {
	idempotencyKey = strings.ToLower(strings.TrimSpace(idempotencyKey))
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 ||
		actorID == targetID || len(idempotencyKey) != 64 {
		return false, domain.ErrInvalidInput
	}
	keyBytes, err := hex.DecodeString(idempotencyKey)
	if err != nil || len(keyBytes) != 32 {
		return false, domain.ErrInvalidInput
	}
	store, ok := s.store.(interface {
		ActivateStaffAccountForProvisioning(context.Context, int64, int64, []byte) (bool, error)
	})
	if !ok {
		return false, domain.ErrInvalidState
	}
	keyHash := sha256.Sum256(append([]byte("tele-arch/auth/staff-provision-key/v1:"), keyBytes...))
	return store.ActivateStaffAccountForProvisioning(ctx, actorID, targetID, keyHash[:])
}
