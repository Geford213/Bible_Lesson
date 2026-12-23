package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	legacydomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identitypostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/adapters/postgres"
	identitydomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This test-only bridge lets the existing PostgreSQL regression suite exercise
// the new Identity & Access adapters while converting its historical fixtures.
// Production code never imports this bridge or the legacy repository package.
type identityStaffAuthRepositoryHarness struct {
	auth        *identitypostgres.StaffAuth
	credentials *identitypostgres.StaffCredentials
}

func newIdentityStaffAuthRepository(pool *pgxpool.Pool) *identityStaffAuthRepositoryHarness {
	return &identityStaffAuthRepositoryHarness{
		auth:        identitypostgres.NewStaffAuth(pool),
		credentials: identitypostgres.NewStaffCredentials(pool),
	}
}

func identityRepositoryError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, identitydomain.ErrNotFound):
		return fmt.Errorf("%v: %w", err, legacydomain.ErrNotFound)
	case errors.Is(err, identitydomain.ErrConflict):
		return legacydomain.ErrConflict
	case errors.Is(err, identitydomain.ErrInvalidInput):
		return legacydomain.ErrInvalidInput
	case errors.Is(err, identitydomain.ErrInvalidState):
		return legacydomain.ErrInvalidState
	case errors.Is(err, identitydomain.ErrRateLimited):
		return legacydomain.ErrRateLimited
	case errors.Is(err, identitydomain.ErrInvalidCredentials):
		return legacydomain.ErrInvalidInput
	default:
		return err
	}
}

func identityCredentials(c identitydomain.StaffCredentials) legacydomain.StaffCredentials {
	roles := make([]string, 0, len(c.Roles))
	for _, role := range c.Roles {
		roles = append(roles, string(role))
	}
	return legacydomain.StaffCredentials{
		ID: int64(c.ID), AuthVersion: c.AuthVersion, DisplayName: c.DisplayName,
		Email: c.Email, PasswordHash: c.PasswordHash, AccountStatus: string(c.Status),
		MustChangePassword: c.MustChangePassword, MFAEnabled: c.MFAEnabled, Roles: roles,
	}
}

func identitySession(s legacydomain.StaffSession) identitydomain.StaffSession {
	return identitydomain.StaffSession{
		StaffID: identitydomain.StaffID(s.StaffID), AuthVersion: s.AuthVersion,
		TokenHash: s.TokenHash, CSRFTokenHash: s.CSRFTokenHash,
		ExpiresAt: s.ExpiresAt, UserAgent: s.UserAgent, IPAddress: s.IPAddress,
	}
}

func (h *identityStaffAuthRepositoryHarness) GetCredentialsByEmail(ctx context.Context, email string) (legacydomain.StaffCredentials, error) {
	c, err := h.credentials.GetCredentialsByEmail(ctx, email)
	if err != nil {
		return legacydomain.StaffCredentials{}, identityRepositoryError(err)
	}
	return identityCredentials(c), nil
}
func (h *identityStaffAuthRepositoryHarness) GetCredentialsByID(ctx context.Context, staffID int64) (legacydomain.StaffCredentials, error) {
	c, err := h.credentials.GetCredentialsByID(ctx, identitydomain.StaffID(staffID))
	if err != nil {
		return legacydomain.StaffCredentials{}, identityRepositoryError(err)
	}
	return identityCredentials(c), nil
}
func (h *identityStaffAuthRepositoryHarness) UpdatePasswordAndRevokeSessions(ctx context.Context, staffID int64, passwordHash string) error {
	return identityRepositoryError(h.credentials.UpdatePasswordAndRevokeSessions(ctx, identitydomain.StaffID(staffID), passwordHash))
}
func (h *identityStaffAuthRepositoryHarness) CreateSession(ctx context.Context, session legacydomain.StaffSession) error {
	return identityRepositoryError(h.auth.CreateSession(ctx, identitySession(session)))
}
func (h *identityStaffAuthRepositoryHarness) GetActiveSessionByTokenHash(ctx context.Context, tokenHash [32]byte) (legacydomain.StaffSessionIdentity, error) {
	principal, expiresAt, lastSeenAt, csrfHash, err := h.auth.GetActiveSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		return legacydomain.StaffSessionIdentity{}, identityRepositoryError(err)
	}
	roles := make([]string, 0, len(principal.Roles))
	for _, role := range principal.Roles {
		roles = append(roles, string(role))
	}
	return legacydomain.StaffSessionIdentity{
		StaffID: int64(principal.ID), DisplayName: principal.DisplayName, Email: principal.Email,
		Roles: roles, MustChangePassword: principal.MustChangePassword,
		MFAAuthenticated: principal.MFAAuthenticated, ExpiresAt: expiresAt,
		LastSeenAt: lastSeenAt, CSRFTokenHash: csrfHash,
	}, nil
}
func (h *identityStaffAuthRepositoryHarness) TouchSessionByTokenHash(ctx context.Context, tokenHash [32]byte, idleTimeout time.Duration) error {
	return identityRepositoryError(h.auth.TouchSessionByTokenHash(ctx, tokenHash, idleTimeout))
}
func (h *identityStaffAuthRepositoryHarness) RevokeSessionByTokenHash(ctx context.Context, tokenHash [32]byte) error {
	return identityRepositoryError(h.auth.RevokeSessionByTokenHash(ctx, tokenHash))
}
func (h *identityStaffAuthRepositoryHarness) ListActiveSessions(ctx context.Context, staffID int64, tokenHash [32]byte, idleTimeout time.Duration) ([]legacydomain.StaffSessionInfo, error) {
	sessions, err := h.auth.ListActiveSessions(ctx, identitydomain.StaffID(staffID), tokenHash, idleTimeout)
	if err != nil {
		return nil, identityRepositoryError(err)
	}
	result := make([]legacydomain.StaffSessionInfo, 0, len(sessions))
	for _, s := range sessions {
		result = append(result, legacydomain.StaffSessionInfo{
			ID: s.ID, UserAgent: s.UserAgent, IPAddress: s.IPAddress,
			CreatedAt: s.CreatedAt, LastSeenAt: s.LastSeenAt, ExpiresAt: s.ExpiresAt, IsCurrent: s.IsCurrent,
		})
	}
	return result, nil
}
func (h *identityStaffAuthRepositoryHarness) RevokeSessionByID(ctx context.Context, staffID, sessionID int64, tokenHash [32]byte) (bool, error) {
	wasCurrent, err := h.auth.RevokeSessionByID(ctx, identitydomain.StaffID(staffID), sessionID, tokenHash)
	return wasCurrent, identityRepositoryError(err)
}
func (h *identityStaffAuthRepositoryHarness) RevokeOtherSessions(ctx context.Context, staffID int64, tokenHash [32]byte) (int64, error) {
	count, err := h.auth.RevokeOtherSessions(ctx, identitydomain.StaffID(staffID), tokenHash)
	return count, identityRepositoryError(err)
}
func (h *identityStaffAuthRepositoryHarness) CreateMFAChallenge(ctx context.Context, hash [32]byte, challenge legacydomain.StaffMFAChallenge) error {
	return identityRepositoryError(h.auth.CreateMFAChallenge(ctx, hash, identitydomain.StaffMFAChallenge{
		StaffID:                 identitydomain.StaffID(challenge.StaffID),
		AuthVersion:             challenge.AuthVersion,
		Type:                    identitydomain.MFAChallengeType(challenge.Type),
		PendingSecretCiphertext: challenge.PendingSecretCiphertext,
		ExpiresAt:               challenge.ExpiresAt,
	}))
}
func (h *identityStaffAuthRepositoryHarness) GetMFAChallenge(ctx context.Context, hash [32]byte) (legacydomain.StaffMFAChallenge, error) {
	c, err := h.auth.GetMFAChallenge(ctx, hash)
	if err != nil {
		return legacydomain.StaffMFAChallenge{}, identityRepositoryError(err)
	}
	return legacydomain.StaffMFAChallenge{
		StaffID: int64(c.StaffID), AuthVersion: c.AuthVersion, Type: string(c.Type),
		PendingSecretCiphertext: c.PendingSecretCiphertext, ExpiresAt: c.ExpiresAt,
	}, nil
}
func (h *identityStaffAuthRepositoryHarness) GetMFAChallengeStaffID(ctx context.Context, hash [32]byte) (int64, error) {
	id, err := h.auth.GetMFAChallengeStaffID(ctx, hash)
	return int64(id), identityRepositoryError(err)
}
func (h *identityStaffAuthRepositoryHarness) GetMFASecretCiphertext(ctx context.Context, staffID int64) ([]byte, error) {
	value, err := h.auth.GetMFASecretCiphertext(ctx, identitydomain.StaffID(staffID))
	return value, identityRepositoryError(err)
}
func (h *identityStaffAuthRepositoryHarness) CompleteMFAEnrollment(ctx context.Context, challengeHash [32]byte, staffID int64, ciphertext []byte, counter int64, hashes [][32]byte, session legacydomain.StaffSession) error {
	return identityRepositoryError(h.auth.CompleteMFAEnrollment(ctx, challengeHash, identitydomain.StaffID(staffID), ciphertext, counter, hashes, identitySession(session)))
}
func (h *identityStaffAuthRepositoryHarness) CompleteMFALogin(ctx context.Context, challengeHash [32]byte, staffID int64, counter *int64, recoveryHash *[32]byte, session legacydomain.StaffSession) error {
	return identityRepositoryError(h.auth.CompleteMFALogin(ctx, challengeHash, identitydomain.StaffID(staffID), counter, recoveryHash, identitySession(session)))
}
func (h *identityStaffAuthRepositoryHarness) RecordStaffMFAReauthentication(ctx context.Context, staffID int64, sessionHash [32]byte, authVersion, counter int64) error {
	return identityRepositoryError(h.auth.RecordStaffMFAReauthentication(ctx, identitydomain.StaffID(staffID), sessionHash, authVersion, counter))
}
func (h *identityStaffAuthRepositoryHarness) GetStaffMFAStatus(ctx context.Context, staffID int64) (legacydomain.StaffMFAStatus, error) {
	s, err := h.auth.GetStaffMFAStatus(ctx, identitydomain.StaffID(staffID))
	if err != nil {
		return legacydomain.StaffMFAStatus{}, identityRepositoryError(err)
	}
	return legacydomain.StaffMFAStatus{
		Enabled: s.Enabled, DeviceConnected: s.DeviceConnected, ConfiguredAt: s.ConfiguredAt,
		RecoveryCodesRemaining: s.RecoveryCodesRemaining, RecoveryCodesLastRotatedAt: s.RecoveryCodesLastRotatedAt,
		DeviceRotationPending: s.DeviceRotationPending, DeviceRotationID: s.DeviceRotationID,
		DeviceRotationExpiresAt: s.DeviceRotationExpiresAt,
	}, nil
}
func (h *identityStaffAuthRepositoryHarness) StartStaffMFADeviceRotation(ctx context.Context, staffID int64, sessionHash [32]byte, counter int64, ciphertext []byte, expiresAt time.Time) (int64, error) {
	id, err := h.auth.StartStaffMFADeviceRotation(ctx, identitydomain.StaffID(staffID), sessionHash, counter, ciphertext, expiresAt)
	return id, identityRepositoryError(err)
}
func (h *identityStaffAuthRepositoryHarness) GetStaffMFADeviceRotation(ctx context.Context, staffID, rotationID int64) (legacydomain.StaffMFADeviceRotation, error) {
	rotation, err := h.auth.GetStaffMFADeviceRotation(ctx, identitydomain.StaffID(staffID), rotationID)
	if err != nil {
		return legacydomain.StaffMFADeviceRotation{}, identityRepositoryError(err)
	}
	return legacydomain.StaffMFADeviceRotation{
		ID: rotation.ID, StaffID: int64(rotation.StaffID),
		PendingSecretCiphertext: rotation.PendingSecretCiphertext,
		ExpiresAt:               rotation.ExpiresAt, Attempts: rotation.Attempts,
	}, nil
}
func (h *identityStaffAuthRepositoryHarness) CompleteStaffMFADeviceRotation(ctx context.Context, staffID, rotationID int64, sessionHash [32]byte, counter int64, hashes [][32]byte) error {
	return identityRepositoryError(h.auth.CompleteStaffMFADeviceRotation(ctx, identitydomain.StaffID(staffID), rotationID, sessionHash, counter, hashes))
}
func (h *identityStaffAuthRepositoryHarness) CancelStaffMFADeviceRotation(ctx context.Context, staffID, rotationID int64, sessionHash [32]byte) error {
	return identityRepositoryError(h.auth.CancelStaffMFADeviceRotation(ctx, identitydomain.StaffID(staffID), rotationID, sessionHash))
}
func (h *identityStaffAuthRepositoryHarness) RotateStaffMFARecoveryCodes(ctx context.Context, staffID int64, counter int64, sessionHash [32]byte, hashes [][32]byte) error {
	return identityRepositoryError(h.auth.RotateStaffMFARecoveryCodes(ctx, identitydomain.StaffID(staffID), counter, sessionHash, hashes))
}

type identityStaffAccountsRepositoryHarness struct {
	accounts *identitypostgres.StaffAccounts
}

func newIdentityStaffAccountsRepository(pool *pgxpool.Pool) *identityStaffAccountsRepositoryHarness {
	return &identityStaffAccountsRepositoryHarness{accounts: identitypostgres.NewStaffAccounts(pool)}
}
func (h *identityStaffAccountsRepositoryHarness) ListStaffAccounts(ctx context.Context, actorID int64) ([]legacydomain.StaffAccountSummary, error) {
	accounts, err := h.accounts.ListStaffAccounts(ctx, identitydomain.StaffID(actorID))
	if err != nil {
		return nil, identityRepositoryError(err)
	}
	result := make([]legacydomain.StaffAccountSummary, 0, len(accounts))
	for _, account := range accounts {
		roles := make([]string, 0, len(account.Roles))
		for _, role := range account.Roles {
			roles = append(roles, string(role))
		}
		result = append(result, legacydomain.StaffAccountSummary{
			ID: int64(account.ID), DisplayName: account.DisplayName, Email: account.Email,
			AccountStatus: string(account.Status), Roles: roles,
			MustChangePassword: account.MustChangePassword, MFAEnabled: account.MFAEnabled,
			MFALastResetAt:            account.MFALastResetAt,
			MFALastResetByDisplayName: account.MFALastResetByDisplayName,
			CreatedAt:                 account.CreatedAt,
		})
	}
	return result, nil
}

func (h *identityStaffAccountsRepositoryHarness) SetStaffAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	return identityRepositoryError(h.accounts.SetStaffAccountStatus(ctx, identitydomain.StaffID(actorID), identitydomain.StaffID(targetID), identitydomain.AccountStatus(status)))
}
func (h *identityStaffAccountsRepositoryHarness) ResetStaffPassword(ctx context.Context, actorID, targetID int64, passwordHash string) error {
	return identityRepositoryError(h.accounts.ResetStaffPassword(ctx, identitydomain.StaffID(actorID), identitydomain.StaffID(targetID), passwordHash))
}
func (h *identityStaffAccountsRepositoryHarness) ResetStaffMFA(ctx context.Context, actorID, targetID int64, sessionHash [32]byte, authVersion int64, confirmationEmail, reason string) error {
	return identityRepositoryError(h.accounts.ResetStaffMFA(ctx, identitydomain.StaffMFAReset{
		ActorID: identitydomain.StaffID(actorID), TargetID: identitydomain.StaffID(targetID),
		ActorSessionTokenHash: sessionHash, ExpectedActorAuthVersion: authVersion,
		ConfirmationEmail: confirmationEmail, Reason: reason,
	}))
}

type identityStaffRolesRepositoryHarness struct {
	roles *identitypostgres.StaffRoles
}

func newIdentityStaffRolesRepository(pool *pgxpool.Pool) *identityStaffRolesRepositoryHarness {
	return &identityStaffRolesRepositoryHarness{roles: identitypostgres.NewStaffRoles(pool)}
}
func (h *identityStaffRolesRepositoryHarness) AssignStaffRole(ctx context.Context, actorID, targetID int64, role string) error {
	return identityRepositoryError(h.roles.AssignStaffRole(ctx, identitydomain.StaffRoleChange{
		ActorID: identitydomain.StaffID(actorID), TargetID: identitydomain.StaffID(targetID), Role: identitydomain.StaffRole(role),
	}))
}
func (h *identityStaffRolesRepositoryHarness) RevokeStaffRole(ctx context.Context, actorID, targetID int64, role string) error {
	return identityRepositoryError(h.roles.RevokeStaffRole(ctx, identitydomain.StaffRoleChange{
		ActorID: identitydomain.StaffID(actorID), TargetID: identitydomain.StaffID(targetID), Role: identitydomain.StaffRole(role),
	}))
}
