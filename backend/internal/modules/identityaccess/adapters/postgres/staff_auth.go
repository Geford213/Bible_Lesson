package postgres

import (
	"context"
	"time"

	legacydomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	legacyrepository "github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffAuth adapts the established transactional staff-authentication
// repository to the Identity & Access session and MFA ports. The repository
// continues to own atomic challenge consumption, TOTP replay protection,
// recovery-code consumption, audit events and session revocation.
type StaffAuth struct {
	legacy *legacyrepository.StaffAuthRepository
}

func NewStaffAuth(pool *pgxpool.Pool) *StaffAuth {
	if pool == nil {
		return &StaffAuth{}
	}
	return &StaffAuth{legacy: legacyrepository.NewStaffAuthRepository(pool)}
}

var (
	_ ports.StaffSessionRepository = (*StaffAuth)(nil)
	_ ports.StaffMFARepository     = (*StaffAuth)(nil)
)

func (r *StaffAuth) available() bool {
	return r != nil && r.legacy != nil
}

func (r *StaffAuth) CreateSession(ctx context.Context, session domain.StaffSession) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.CreateSession(ctx, toLegacyStaffSession(session)); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) GetActiveSessionByTokenHash(
	ctx context.Context,
	tokenHash [32]byte,
) (domain.StaffPrincipal, time.Time, time.Time, [32]byte, error) {
	if !r.available() {
		return domain.StaffPrincipal{}, time.Time{}, time.Time{}, [32]byte{}, domain.ErrInvalidState
	}
	identity, err := r.legacy.GetActiveSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		return domain.StaffPrincipal{}, time.Time{}, time.Time{}, [32]byte{}, mapStaffRepositoryError(err)
	}
	roles := make([]domain.StaffRole, 0, len(identity.Roles))
	for _, role := range identity.Roles {
		roles = append(roles, domain.StaffRole(role))
	}
	principal := domain.StaffPrincipal{
		ID:                 domain.StaffID(identity.StaffID),
		DisplayName:        identity.DisplayName,
		Email:              identity.Email,
		Roles:              roles,
		MustChangePassword: identity.MustChangePassword,
		MFAAuthenticated:   identity.MFAAuthenticated,
	}
	return principal, identity.ExpiresAt, identity.LastSeenAt, identity.CSRFTokenHash, nil
}

func (r *StaffAuth) TouchSessionByTokenHash(ctx context.Context, tokenHash [32]byte, idleTimeout time.Duration) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.TouchSessionByTokenHash(ctx, tokenHash, idleTimeout); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) RevokeSessionByTokenHash(ctx context.Context, tokenHash [32]byte) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.RevokeSessionByTokenHash(ctx, tokenHash); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) ListActiveSessions(
	ctx context.Context,
	staffID domain.StaffID,
	currentTokenHash [32]byte,
	idleTimeout time.Duration,
) ([]domain.StaffSessionInfo, error) {
	if !r.available() {
		return nil, domain.ErrInvalidState
	}
	sessions, err := r.legacy.ListActiveSessions(ctx, int64(staffID), currentTokenHash, idleTimeout)
	if err != nil {
		return nil, mapStaffRepositoryError(err)
	}
	result := make([]domain.StaffSessionInfo, 0, len(sessions))
	for _, session := range sessions {
		result = append(result, domain.StaffSessionInfo{
			ID: session.ID, UserAgent: session.UserAgent, IPAddress: session.IPAddress,
			CreatedAt: session.CreatedAt, LastSeenAt: session.LastSeenAt,
			ExpiresAt: session.ExpiresAt, IsCurrent: session.IsCurrent,
		})
	}
	return result, nil
}

func (r *StaffAuth) RevokeSessionByID(
	ctx context.Context,
	staffID domain.StaffID,
	sessionID int64,
	currentTokenHash [32]byte,
) (bool, error) {
	if !r.available() {
		return false, domain.ErrInvalidState
	}
	wasCurrent, err := r.legacy.RevokeSessionByID(ctx, int64(staffID), sessionID, currentTokenHash)
	if err != nil {
		return false, mapStaffRepositoryError(err)
	}
	return wasCurrent, nil
}

func (r *StaffAuth) RevokeOtherSessions(
	ctx context.Context,
	staffID domain.StaffID,
	currentTokenHash [32]byte,
) (int64, error) {
	if !r.available() {
		return 0, domain.ErrInvalidState
	}
	count, err := r.legacy.RevokeOtherSessions(ctx, int64(staffID), currentTokenHash)
	if err != nil {
		return 0, mapStaffRepositoryError(err)
	}
	return count, nil
}

func (r *StaffAuth) CreateMFAChallenge(
	ctx context.Context,
	tokenHash [32]byte,
	challenge domain.StaffMFAChallenge,
) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	err := r.legacy.CreateMFAChallenge(ctx, tokenHash, legacydomain.StaffMFAChallenge{
		StaffID: int64(challenge.StaffID), AuthVersion: challenge.AuthVersion,
		Type: string(challenge.Type), PendingSecretCiphertext: challenge.PendingSecretCiphertext,
		ExpiresAt: challenge.ExpiresAt,
	})
	if err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) GetMFAChallenge(ctx context.Context, tokenHash [32]byte) (domain.StaffMFAChallenge, error) {
	if !r.available() {
		return domain.StaffMFAChallenge{}, domain.ErrInvalidState
	}
	challenge, err := r.legacy.GetMFAChallenge(ctx, tokenHash)
	if err != nil {
		return domain.StaffMFAChallenge{}, mapStaffRepositoryError(err)
	}
	return domain.StaffMFAChallenge{
		StaffID: domain.StaffID(challenge.StaffID), AuthVersion: challenge.AuthVersion,
		Type:                    domain.MFAChallengeType(challenge.Type),
		PendingSecretCiphertext: challenge.PendingSecretCiphertext, ExpiresAt: challenge.ExpiresAt,
	}, nil
}

func (r *StaffAuth) GetMFAChallengeStaffID(ctx context.Context, tokenHash [32]byte) (domain.StaffID, error) {
	if !r.available() {
		return 0, domain.ErrInvalidState
	}
	staffID, err := r.legacy.GetMFAChallengeStaffID(ctx, tokenHash)
	if err != nil {
		return 0, mapStaffRepositoryError(err)
	}
	return domain.StaffID(staffID), nil
}

func (r *StaffAuth) GetMFASecretCiphertext(ctx context.Context, staffID domain.StaffID) ([]byte, error) {
	if !r.available() {
		return nil, domain.ErrInvalidState
	}
	ciphertext, err := r.legacy.GetMFASecretCiphertext(ctx, int64(staffID))
	if err != nil {
		return nil, mapStaffRepositoryError(err)
	}
	return ciphertext, nil
}

func (r *StaffAuth) CompleteMFAEnrollment(
	ctx context.Context,
	tokenHash [32]byte,
	staffID domain.StaffID,
	secretCiphertext []byte,
	counter int64,
	recoveryHashes [][32]byte,
	session domain.StaffSession,
) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.CompleteMFAEnrollment(
		ctx, tokenHash, int64(staffID), secretCiphertext, counter, recoveryHashes,
		toLegacyStaffSession(session),
	); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) CompleteMFALogin(
	ctx context.Context,
	tokenHash [32]byte,
	staffID domain.StaffID,
	counter *int64,
	recoveryHash *[32]byte,
	session domain.StaffSession,
) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.CompleteMFALogin(
		ctx, tokenHash, int64(staffID), counter, recoveryHash, toLegacyStaffSession(session),
	); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) RecordStaffMFAReauthentication(
	ctx context.Context,
	staffID domain.StaffID,
	sessionTokenHash [32]byte,
	expectedAuthVersion, currentCounter int64,
) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.RecordStaffMFAReauthentication(
		ctx, int64(staffID), sessionTokenHash, expectedAuthVersion, currentCounter,
	); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) GetStaffMFAStatus(ctx context.Context, staffID domain.StaffID) (domain.StaffMFAStatus, error) {
	if !r.available() {
		return domain.StaffMFAStatus{}, domain.ErrInvalidState
	}
	status, err := r.legacy.GetStaffMFAStatus(ctx, int64(staffID))
	if err != nil {
		return domain.StaffMFAStatus{}, mapStaffRepositoryError(err)
	}
	return domain.StaffMFAStatus{
		Enabled: status.Enabled, DeviceConnected: status.DeviceConnected,
		ConfiguredAt: status.ConfiguredAt, RecoveryCodesRemaining: status.RecoveryCodesRemaining,
		RecoveryCodesLastRotatedAt: status.RecoveryCodesLastRotatedAt,
		DeviceRotationPending:      status.DeviceRotationPending, DeviceRotationID: status.DeviceRotationID,
		DeviceRotationExpiresAt: status.DeviceRotationExpiresAt,
	}, nil
}

func (r *StaffAuth) StartStaffMFADeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	sessionTokenHash [32]byte,
	currentCounter int64,
	pendingCiphertext []byte,
	expiresAt time.Time,
) (int64, error) {
	if !r.available() {
		return 0, domain.ErrInvalidState
	}
	id, err := r.legacy.StartStaffMFADeviceRotation(
		ctx, int64(staffID), sessionTokenHash, currentCounter, pendingCiphertext, expiresAt,
	)
	if err != nil {
		return 0, mapStaffRepositoryError(err)
	}
	return id, nil
}

func (r *StaffAuth) GetStaffMFADeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	rotationID int64,
) (domain.StaffMFADeviceRotation, error) {
	if !r.available() {
		return domain.StaffMFADeviceRotation{}, domain.ErrInvalidState
	}
	rotation, err := r.legacy.GetStaffMFADeviceRotation(ctx, int64(staffID), rotationID)
	if err != nil {
		return domain.StaffMFADeviceRotation{}, mapStaffRepositoryError(err)
	}
	return domain.StaffMFADeviceRotation{
		ID: rotation.ID, StaffID: domain.StaffID(rotation.StaffID),
		PendingSecretCiphertext: rotation.PendingSecretCiphertext,
		ExpiresAt:               rotation.ExpiresAt, Attempts: rotation.Attempts,
	}, nil
}

func (r *StaffAuth) CompleteStaffMFADeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	rotationID int64,
	sessionTokenHash [32]byte,
	newCounter int64,
	recoveryHashes [][32]byte,
) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.CompleteStaffMFADeviceRotation(
		ctx, int64(staffID), rotationID, sessionTokenHash, newCounter, recoveryHashes,
	); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) CancelStaffMFADeviceRotation(
	ctx context.Context,
	staffID domain.StaffID,
	rotationID int64,
	sessionTokenHash [32]byte,
) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.CancelStaffMFADeviceRotation(ctx, int64(staffID), rotationID, sessionTokenHash); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func (r *StaffAuth) RotateStaffMFARecoveryCodes(
	ctx context.Context,
	staffID domain.StaffID,
	currentCounter int64,
	sessionTokenHash [32]byte,
	recoveryHashes [][32]byte,
) error {
	if !r.available() {
		return domain.ErrInvalidState
	}
	if err := r.legacy.RotateStaffMFARecoveryCodes(
		ctx, int64(staffID), currentCounter, sessionTokenHash, recoveryHashes,
	); err != nil {
		return mapStaffRepositoryError(err)
	}
	return nil
}

func toLegacyStaffSession(session domain.StaffSession) legacydomain.StaffSession {
	return legacydomain.StaffSession{
		StaffID: int64(session.StaffID), AuthVersion: session.AuthVersion,
		TokenHash: session.TokenHash, CSRFTokenHash: session.CSRFTokenHash,
		ExpiresAt: session.ExpiresAt, UserAgent: session.UserAgent, IPAddress: session.IPAddress,
	}
}
