package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/mail"
	"strings"
	"time"

	authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
 repository "github.com/Quantum103/Tele_arch/user-service/internal/repo"
)

type StaffManagementStore interface {
	ListStaffAuditEvents(context.Context, int64, int, int64) (models.StaffAuditEventsPage, error)
	ListStaffAccounts(context.Context, int64) ([]models.StaffAccountSummary, error)
	ListStudentsForStaff(context.Context, int64) ([]models.AdminStudent, error)
	SetStudentLabel(context.Context, int64, int64, string) error
	AssignStudentCurator(context.Context, int64, int64, int64) error
	EndStudentCuratorAssignment(context.Context, int64, int64) error
	AssignStaffRole(context.Context, int64, int64, string) error
	RevokeStaffRole(context.Context, int64, int64, string) error
}

type StaffAccountAuth interface {
	ProvisionStaffAccount(context.Context, string, string) (authclient.StaffAccountProvision, error)
	ResetStaffPasswordWithIdempotencyKey(context.Context, int64, int64, string) (string, error)
	SetStaffAccountStatus(context.Context, int64, int64, string) error
	ResetStaffMFAByAdmin(context.Context, int64, int64, string, string, string, string, string) error
}

type StaffManagementService struct {
	store StaffManagementStore
	auth  StaffAccountAuth
}

func NewStaffManagementService(store StaffManagementStore) *StaffManagementService {
	return &StaffManagementService{store: store}
}

func NewStaffManagementServiceWithAuth(store StaffManagementStore, auth StaffAccountAuth) *StaffManagementService {
	return &StaffManagementService{store: store, auth: auth}
}

type staffAuthorizationReader interface {
	GetStaffAuthorizationSnapshot(context.Context, int64) (authclient.StaffAuthorizationSnapshot, error)
}

type staffAuthorizationProjectionWriter interface {
	SyncStaffAuthorizationProjectionWithPermissions(context.Context, int64, string, []string, []string, int64, string) error
}

type staffBusinessProvisioningStore interface {
	CreateStaffBusinessProfile(context.Context, int64, int64, string, string) (models.StaffAccountSummary, error)
	GetStaffBusinessProvisioningState(context.Context, int64, string) (string, error)
	SyncStaffAuthorizationProjectionWithPermissions(context.Context, int64, string, []string, []string, int64, string) error
	SetStaffBusinessProvisioningState(context.Context, int64, string, string) error
}

type staffBusinessProfileProjectionWriter interface {
	EnsureStaffBusinessProfileProjection(context.Context, int64, string) error
}

type staffManagementDirectoryReader interface {
	ListStaffManagementAccounts(context.Context, int64) ([]authclient.StaffManagementAccount, error)
}

// SyncStaffActorProjection persists only the trusted Auth-issued authorization
// snapshot and User-owned display profile. It is called by the staff-session
// middleware after Auth validates the session and the current revision.
func (s *StaffManagementService) SyncStaffActorProjection(ctx context.Context, identity authclient.StaffIdentity) error {
	if s == nil || s.store == nil || identity.StaffID <= 0 ||
		identity.AuthorizationRevision <= 0 || identity.Email == "" ||
		!identity.MFAAuthenticated || identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
		return models.ErrUnauthorized
	}
	actorID, revision, ok := repository.ActorRLSIdentity(ctx)
	if !ok || actorID != identity.StaffID || revision != identity.AuthorizationRevision {
		return models.ErrUnauthorized
	}
	profileWriter, ok := s.store.(staffBusinessProfileProjectionWriter)
	if !ok {
		return models.ErrInvalidState
	}
	projection, ok := s.store.(staffAuthorizationProjectionWriter)
	if !ok {
		return models.ErrInvalidState
	}
	displayName := strings.TrimSpace(identity.DisplayName)
	if displayName == "" {
		displayName = fmt.Sprintf("Staff %d", identity.StaffID)
	}
	if err := profileWriter.EnsureStaffBusinessProfileProjection(ctx, identity.StaffID, displayName); err != nil {
		return err
	}
	return projection.SyncStaffAuthorizationProjectionWithPermissions(
		ctx, identity.StaffID, "active", identity.Roles, identity.Permissions,
		identity.AuthorizationRevision, identity.Email,
	)
}

func (s *StaffManagementService) requireCurrentStaffAuthorization(ctx context.Context, staffID int64, roles ...string) (authclient.StaffAuthorizationSnapshot, error) {
	if s == nil || s.auth == nil || s.store == nil || staffID <= 0 {
		return authclient.StaffAuthorizationSnapshot{}, models.ErrServiceUnavailable
	}
	reader, ok := s.auth.(staffAuthorizationReader)
	if !ok {
		return authclient.StaffAuthorizationSnapshot{}, models.ErrServiceUnavailable
	}
	projection, ok := s.store.(staffAuthorizationProjectionWriter)
	if !ok {
		return authclient.StaffAuthorizationSnapshot{}, models.ErrInvalidState
	}
	var snapshot authclient.StaffAuthorizationSnapshot
	var err error
	if repository.HasActorRLSContext(ctx) {
		actorID, actorRevision, valid := repository.ActorRLSIdentity(ctx)
		// The method argument is an application-level selector, never an
		// override for the authenticated principal already bound by middleware.
		if !valid || actorID != staffID {
			return authclient.StaffAuthorizationSnapshot{}, models.ErrUnauthorized
		}
		snapshot, err = reader.GetStaffAuthorizationSnapshot(ctx, staffID)
		if err != nil {
			return authclient.StaffAuthorizationSnapshot{}, err
		}
		if snapshot.StaffID != staffID || snapshot.AuthStatus != "active" ||
			snapshot.AuthorizationRevision <= 0 || actorRevision != snapshot.AuthorizationRevision {
			return authclient.StaffAuthorizationSnapshot{}, models.ErrUnauthorized
		}
	} else {
		snapshot, err = reader.GetStaffAuthorizationSnapshot(ctx, staffID)
		if err != nil {
			return authclient.StaffAuthorizationSnapshot{}, err
		}
		if snapshot.StaffID != staffID || snapshot.AuthStatus != "active" || snapshot.AuthorizationRevision <= 0 {
			return authclient.StaffAuthorizationSnapshot{}, models.ErrUnauthorized
		}
	}
	if len(roles) > 0 {
		allowed := false
		for _, required := range roles {
			for _, actual := range snapshot.RoleCodes {
				if required == actual {
					allowed = true
					break
				}
			}
			if allowed {
				break
			}
		}
		if !allowed {
			return authclient.StaffAuthorizationSnapshot{}, models.ErrUnauthorized
		}
	}
	profileWriter, ok := s.store.(staffBusinessProfileProjectionWriter)
	if !ok {
		return authclient.StaffAuthorizationSnapshot{}, models.ErrInvalidState
	}
	displayName := fmt.Sprintf("Staff %d", snapshot.StaffID)
	if err := profileWriter.EnsureStaffBusinessProfileProjection(ctx, snapshot.StaffID, displayName); err != nil {
		return authclient.StaffAuthorizationSnapshot{}, err
	}
	if err := projection.SyncStaffAuthorizationProjectionWithPermissions(ctx, snapshot.StaffID, snapshot.AuthStatus,
		snapshot.RoleCodes, snapshot.Permissions, snapshot.AuthorizationRevision, snapshot.LoginEmail); err != nil {
		return authclient.StaffAuthorizationSnapshot{}, err
	}
	return snapshot, nil
}

func (s *StaffManagementService) ListStudents(ctx context.Context, actorID int64) ([]models.AdminStudent, error) {
	if s == nil || s.store == nil || actorID <= 0 {
		return nil, models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator", "curator"); err != nil {
		return nil, err
	}
	return s.store.ListStudentsForStaff(ctx, actorID)
}

func (s *StaffManagementService) SetStudentLabel(ctx context.Context, actorID, studentID int64, label string) error {
	if s == nil || s.store == nil || actorID <= 0 || studentID <= 0 {
		return models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator", "curator"); err != nil {
		return err
	}
	return s.store.SetStudentLabel(ctx, actorID, studentID, label)
}

func (s *StaffManagementService) AssignCurator(ctx context.Context, actorID, studentID, curatorID int64) error {
	if s == nil || s.store == nil || actorID <= 0 || studentID <= 0 || curatorID <= 0 {
		return models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return err
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, curatorID, "curator"); err != nil {
		return err
	}
	return s.store.AssignStudentCurator(ctx, actorID, studentID, curatorID)
}

func (s *StaffManagementService) EndCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if s == nil || s.store == nil || actorID <= 0 || studentID <= 0 {
		return models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return err
	}
	return s.store.EndStudentCuratorAssignment(ctx, actorID, studentID)
}


func requireValidatedStaffActorContext(ctx context.Context, actorID int64) error {
	if !repository.HasActorRLSContext(ctx) {
		return models.ErrUnauthorized
	}
	validatedActorID, _, ok := repository.ActorRLSIdentity(ctx)
	if !ok || validatedActorID != actorID {
		return models.ErrUnauthorized
	}
	return nil
}

func (s *StaffManagementService) AssignStaffRole(ctx context.Context, actorID, targetID int64, role string) error {
	if s == nil || s.store == nil || s.auth == nil || actorID <= 0 || targetID <= 0 || actorID == targetID ||
		(role != "administrator" && role != "curator") {
		return models.ErrInvalidInput
	}
	if err := requireValidatedStaffActorContext(ctx, actorID); err != nil {
		return err
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return err
	}
	authz, ok := s.auth.(interface {
		GetStaffAuthorizationSnapshot(context.Context, int64) (authclient.StaffAuthorizationSnapshot, error)
		GrantStaffRole(context.Context, int64, int64, int64, string) (authclient.StaffAuthorizationSnapshot, error)
	})
	if !ok {
		return models.ErrInvalidState
	}
	targetSnapshot, err := authz.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil {
		return err
	}
	if targetSnapshot.StaffID != targetID || targetSnapshot.AuthorizationRevision <= 0 {
		return models.ErrServiceUnavailable
	}
	projection, ok := s.store.(interface {
		SyncStaffAuthorizationProjectionWithPermissions(context.Context, int64, string, []string, []string, int64, string) error
	})
	if !ok {
		return models.ErrInvalidState
	}
	snapshot, err := authz.GrantStaffRole(ctx, actorID, targetSnapshot.AuthorizationRevision, targetID, role)
	if err != nil {
		return err
	}
	return projection.SyncStaffAuthorizationProjectionWithPermissions(ctx, snapshot.StaffID, snapshot.AuthStatus,
		snapshot.RoleCodes, snapshot.Permissions, snapshot.AuthorizationRevision, snapshot.LoginEmail)
}

func (s *StaffManagementService) RevokeStaffRole(ctx context.Context, actorID, targetID int64, role string) error {
	if s == nil || s.store == nil || s.auth == nil || actorID <= 0 || targetID <= 0 || actorID == targetID ||
		(role != "administrator" && role != "curator") {
		return models.ErrInvalidInput
	}
	if err := requireValidatedStaffActorContext(ctx, actorID); err != nil {
		return err
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return err
	}
	authz, ok := s.auth.(interface {
		GetStaffAuthorizationSnapshot(context.Context, int64) (authclient.StaffAuthorizationSnapshot, error)
		RevokeStaffRole(context.Context, int64, int64, int64, string) (authclient.StaffAuthorizationSnapshot, error)
	})
	if !ok {
		return models.ErrInvalidState
	}
	targetSnapshot, err := authz.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil {
		return err
	}
	if targetSnapshot.StaffID != targetID || targetSnapshot.AuthorizationRevision <= 0 {
		return models.ErrServiceUnavailable
	}
	projection, ok := s.store.(interface {
		SyncStaffAuthorizationProjectionWithPermissions(context.Context, int64, string, []string, []string, int64, string) error
	})
	if !ok {
		return models.ErrInvalidState
	}
	snapshot, err := authz.RevokeStaffRole(ctx, actorID, targetSnapshot.AuthorizationRevision, targetID, role)
	if err != nil {
		return err
	}
	return projection.SyncStaffAuthorizationProjectionWithPermissions(ctx, snapshot.StaffID, snapshot.AuthStatus,
		snapshot.RoleCodes, snapshot.Permissions, snapshot.AuthorizationRevision, snapshot.LoginEmail)
}

func (s *StaffManagementService) ListStaffAccounts(ctx context.Context, actorID int64) ([]models.StaffAccountSummary, error) {
	if s == nil || s.store == nil || s.auth == nil || actorID <= 0 {
		return nil, models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return nil, err
	}
	directoryReader, ok := s.auth.(staffManagementDirectoryReader)
	if !ok {
		return nil, models.ErrServiceUnavailable
	}
	profiles, err := s.store.ListStaffAccounts(ctx, actorID)
	if err != nil {
		return nil, err
	}
	authAccounts, err := directoryReader.ListStaffManagementAccounts(ctx, actorID)
	if err != nil {
		return nil, err
	}

	displayNames := make(map[int64]string, len(profiles))
	for _, profile := range profiles {
		if profile.ID > 0 && strings.TrimSpace(profile.DisplayName) != "" {
			displayNames[profile.ID] = strings.TrimSpace(profile.DisplayName)
		}
	}
	// Auth is authoritative for account lifecycle, roles, password and MFA state.
	// Profiles are optional during legacy cutover; keep an explicit safe fallback
	// rather than silently dropping an Auth account without a User projection.
	result := make([]models.StaffAccountSummary, 0, len(authAccounts))
	for _, account := range authAccounts {
		displayName := displayNames[account.StaffID]
		if displayName == "" {
			displayName = fmt.Sprintf("Staff %d", account.StaffID)
		}
		roles := append([]string(nil), account.Roles...)
		if roles == nil {
			roles = []string{}
		}
		result = append(result, models.StaffAccountSummary{
			ID: account.StaffID,
			DisplayName: displayName,
			Email: account.Email,
			AccountStatus: account.AccountStatus,
			MustChangePassword: account.MustChangePassword,
			MFAEnabled: account.MFAEnabled,
			MFALastResetAt: account.MFALastResetAt,
			MFALastResetBy: account.MFALastResetBy,
			Roles: roles,
			CreatedAt: account.CreatedAt,
		})
	}
	return result, nil
}

func (s *StaffManagementService) ListStaffAuditEvents(ctx context.Context, actorID int64, limit int, beforeID int64) (models.StaffAuditEventsPage, error) {
	if s == nil || s.store == nil || actorID <= 0 {
		return models.StaffAuditEventsPage{}, models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return models.StaffAuditEventsPage{}, err
	}
	if limit == 0 {
		limit = 50
	}
	return s.store.ListStaffAuditEvents(ctx, actorID, limit, beforeID)
}

func validStaffEmail(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value && len(value) <= 254
}

// CreateStaffAccount is a two-service onboarding saga: Auth creates an inactive
// credential record; User Service then activates it with the first business role.
// A failure in the second step deliberately leaves a non-authenticating account.
func newStaffProvisioningIdempotencyKey() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil { return "", fmt.Errorf("generate staff provisioning idempotency key: %w", err) }
	return hex.EncodeToString(raw), nil
}

func staffProvisioningRoleCommandKey(idempotencyKey string) string {
	digest := sha256.Sum256([]byte("tele-arch/user/staff-provision-role/v1:" + strings.ToLower(strings.TrimSpace(idempotencyKey))))
	return hex.EncodeToString(digest[:])
}

// CreateStaffAccount is retained for in-process compatibility. HTTP callers
// should pass a stable key through CreateStaffAccountWithIdempotencyKey.
func (s *StaffManagementService) CreateStaffAccount(ctx context.Context, actorID int64, displayName, email, roleCode string) (models.CreatedStaffAccount, error) {
	key, err := newStaffProvisioningIdempotencyKey()
	if err != nil { return models.CreatedStaffAccount{}, err }
	return s.CreateStaffAccountWithIdempotencyKey(ctx, actorID, displayName, email, roleCode, key)
}

// CreateStaffAccountWithIdempotencyKey resumes the durable cross-service
// onboarding saga. Auth owns credentials and roles; User owns the profile.
// Completed replays are read-only and never reactivate a later-disabled account.
func (s *StaffManagementService) CreateStaffAccountWithIdempotencyKey(
	ctx context.Context, actorID int64, displayName, email, roleCode, idempotencyKey string,
) (models.CreatedStaffAccount, error) {
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	roleCode = strings.TrimSpace(roleCode)
	idempotencyKey = strings.ToLower(strings.TrimSpace(idempotencyKey))
	if s == nil || s.store == nil || s.auth == nil || actorID <= 0 ||
		displayName == "" || len(displayName) > 200 || !validStaffEmail(email) ||
		(roleCode != "administrator" && roleCode != "curator") || len(idempotencyKey) != 64 {
		return models.CreatedStaffAccount{}, models.ErrInvalidInput
	}
	if _, err := hex.DecodeString(idempotencyKey); err != nil { return models.CreatedStaffAccount{}, models.ErrInvalidInput }
	if err := requireValidatedStaffActorContext(ctx, actorID); err != nil { return models.CreatedStaffAccount{}, err }
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil { return models.CreatedStaffAccount{}, err }

	provisioner, ok := s.store.(staffBusinessProvisioningStore)
	if !ok { return models.CreatedStaffAccount{}, models.ErrInvalidState }
	idempotentProvisioner, ok := s.auth.(interface {
		ProvisionStaffAccountWithIdempotencyKey(context.Context, int64, string, string, string, string) (authclient.StaffAccountProvision, error)
	})
	if !ok { return models.CreatedStaffAccount{}, models.ErrInvalidState }
	authz, ok := s.auth.(staffAuthorizationReader)
	if !ok { return models.CreatedStaffAccount{}, models.ErrInvalidState }

	provision, err := idempotentProvisioner.ProvisionStaffAccountWithIdempotencyKey(ctx, actorID, displayName, email, roleCode, idempotencyKey)
	if err != nil { return models.CreatedStaffAccount{}, err }
	account, err := provisioner.CreateStaffBusinessProfile(ctx, actorID, provision.StaffID, displayName, idempotencyKey)
	if err != nil { return models.CreatedStaffAccount{}, err }
	state, err := provisioner.GetStaffBusinessProvisioningState(ctx, provision.StaffID, idempotencyKey)
	if err != nil { return models.CreatedStaffAccount{}, err }

	// A completed replay must not reverse later staff-management decisions.
	if state == "active" {
		return s.completedStaffProvisioningResult(ctx, actorID, provision, account, authz, provisioner)
	}

	// This command has its own durable User ledger and Auth idempotency key.
	// It resumes when Auth committed the grant but User lost the response.
	roleCommandKey := staffProvisioningRoleCommandKey(idempotencyKey)
	if err := s.AssignStaffRoleWithIdempotencyKey(ctx, actorID, provision.StaffID, roleCode, roleCommandKey); err != nil {
		return models.CreatedStaffAccount{}, err
	}
	snapshot, err := authz.GetStaffAuthorizationSnapshot(ctx, provision.StaffID)
	if err != nil { return models.CreatedStaffAccount{}, err }
	if snapshot.StaffID != provision.StaffID || snapshot.AuthorizationRevision <= 0 || !containsStaffRole(snapshot.RoleCodes, roleCode) {
		return models.CreatedStaffAccount{}, models.ErrConflict
	}
	if snapshot.AuthStatus != "inactive" && snapshot.AuthStatus != "active" { return models.CreatedStaffAccount{}, models.ErrInvalidState }
	if err := provisioner.SetStaffBusinessProvisioningState(ctx, provision.StaffID, "pending", "role_assigned"); err != nil {
		// A concurrent retry may have advanced the same durable operation all
		// the way to active after our earlier state read. Reconcile that commit
		// instead of returning a conflict for an already-completed operation.
		latestState, stateErr := provisioner.GetStaffBusinessProvisioningState(ctx, provision.StaffID, idempotencyKey)
		if stateErr == nil && latestState == "active" {
			return s.completedStaffProvisioningResult(ctx, actorID, provision, account, authz, provisioner)
		}
		return models.CreatedStaffAccount{}, err
	}

	// Auth commits the activation marker with the status transition. A replay
	// after a later administrator deactivated this account is a no-op, not an
	// instruction to reactivate it.
	activation, ok := s.auth.(interface {
		ActivateStaffAccountForProvisioning(context.Context, int64, int64, string) (bool, error)
	})
	if !ok {
		return models.CreatedStaffAccount{}, models.ErrInvalidState
	}
	activationCompleted, err := activation.ActivateStaffAccountForProvisioning(
		ctx, actorID, provision.StaffID, idempotencyKey,
	)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	if !activationCompleted {
		return models.CreatedStaffAccount{}, models.ErrServiceUnavailable
	}
	snapshot, err = authz.GetStaffAuthorizationSnapshot(ctx, provision.StaffID)
	if err != nil { return models.CreatedStaffAccount{}, err }
	if snapshot.StaffID != provision.StaffID ||
		(snapshot.AuthStatus != "active" && snapshot.AuthStatus != "inactive") ||
		!containsStaffRole(snapshot.RoleCodes, roleCode) {
		return models.CreatedStaffAccount{}, models.ErrInvalidState
	}
	if err := provisioner.SyncStaffAuthorizationProjectionWithPermissions(ctx, snapshot.StaffID, snapshot.AuthStatus, snapshot.RoleCodes, snapshot.Permissions, snapshot.AuthorizationRevision, snapshot.LoginEmail); err != nil {
		return models.CreatedStaffAccount{}, err
	}
	if err := provisioner.SetStaffBusinessProvisioningState(ctx, provision.StaffID, "active", "active"); err != nil {
		// If the final UPDATE committed but its response was lost, verify the
		// authoritative User state and return the same completed result.
		latestState, stateErr := provisioner.GetStaffBusinessProvisioningState(ctx, provision.StaffID, idempotencyKey)
		if stateErr == nil && latestState == "active" {
			return s.completedStaffProvisioningResult(ctx, actorID, provision, account, authz, provisioner)
		}
		return models.CreatedStaffAccount{}, err
	}
	account.Email, account.AccountStatus = snapshot.LoginEmail, snapshot.AuthStatus
	account.Roles = append([]string(nil), snapshot.RoleCodes...)
	account, err = s.mergeStaffSecurityStateFromAuth(ctx, actorID, account)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	return models.CreatedStaffAccount{Account: account, TemporaryPassword: provision.TemporaryPassword}, nil
}

// completedStaffProvisioningResult reconciles an operation that User has
// durably marked active. It always reads the current Auth-owned state and never
// replays role assignment or activation, so later disable/revoke operations win.
func (s *StaffManagementService) completedStaffProvisioningResult(
	ctx context.Context,
	actorID int64,
	provision authclient.StaffAccountProvision,
	account models.StaffAccountSummary,
	authz staffAuthorizationReader,
	provisioner staffBusinessProvisioningStore,
) (models.CreatedStaffAccount, error) {
	snapshot, err := authz.GetStaffAuthorizationSnapshot(ctx, provision.StaffID)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	if snapshot.StaffID != provision.StaffID || snapshot.AuthorizationRevision <= 0 {
		return models.CreatedStaffAccount{}, models.ErrServiceUnavailable
	}
	if err := provisioner.SyncStaffAuthorizationProjectionWithPermissions(
		ctx, snapshot.StaffID, snapshot.AuthStatus, snapshot.RoleCodes, snapshot.Permissions,
		snapshot.AuthorizationRevision, snapshot.LoginEmail,
	); err != nil {
		return models.CreatedStaffAccount{}, err
	}
	account.Email, account.AccountStatus = snapshot.LoginEmail, snapshot.AuthStatus
	account.Roles = append([]string(nil), snapshot.RoleCodes...)
	account, err = s.mergeStaffSecurityStateFromAuth(ctx, actorID, account)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	return models.CreatedStaffAccount{Account: account, TemporaryPassword: provision.TemporaryPassword}, nil
}

func (s *StaffManagementService) mergeStaffSecurityStateFromAuth(
	ctx context.Context,
	actorID int64,
	account models.StaffAccountSummary,
) (models.StaffAccountSummary, error) {
	directoryReader, ok := s.auth.(staffManagementDirectoryReader)
	if !ok {
		return models.StaffAccountSummary{}, models.ErrServiceUnavailable
	}
	accounts, err := directoryReader.ListStaffManagementAccounts(ctx, actorID)
	if err != nil {
		return models.StaffAccountSummary{}, err
	}
	for _, current := range accounts {
		if current.StaffID != account.ID {
			continue
		}
		account.Email = current.Email
		account.AccountStatus = current.AccountStatus
		account.MustChangePassword = current.MustChangePassword
		account.MFAEnabled = current.MFAEnabled
		account.MFALastResetAt = current.MFALastResetAt
		account.MFALastResetBy = current.MFALastResetBy
		account.Roles = append([]string(nil), current.Roles...)
		account.CreatedAt = current.CreatedAt
		return account, nil
	}
	return models.StaffAccountSummary{}, models.ErrNotFound
}

func containsStaffRole(roles []string, want string) bool {
	for _, role := range roles { if role == want { return true } }
	return false
}

func (s *StaffManagementService) SetAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if s == nil || s.auth == nil || actorID <= 0 || targetID <= 0 || actorID == targetID ||
		(status != "active" && status != "inactive") {
		return models.ErrInvalidInput
	}
	return s.auth.SetStaffAccountStatus(ctx, actorID, targetID, status)
}

func (s *StaffManagementService) ResetPassword(ctx context.Context, actorID, targetID int64, idempotencyKey string) (string, error) {
	if s == nil || s.auth == nil || actorID <= 0 || targetID <= 0 || actorID == targetID {
		return "", models.ErrInvalidInput
	}
	return s.auth.ResetStaffPasswordWithIdempotencyKey(ctx, actorID, targetID, idempotencyKey)
}

func (s *StaffManagementService) ResetStaffMFA(
	ctx context.Context,
	actorID, targetID int64,
	sessionToken, currentPassword, totpCode, confirmationEmail, reason string,
) error {
	if s == nil || s.auth == nil || actorID <= 0 || targetID <= 0 || actorID == targetID {
		return models.ErrInvalidInput
	}
	return s.auth.ResetStaffMFAByAdmin(ctx, actorID, targetID, sessionToken,
		currentPassword, totpCode, confirmationEmail, reason)
}


type staffStudentAccessStore interface {
	CanStaffAccessStudent(context.Context, int64, int64) error
}

func (s *StaffManagementService) CanAccessStudent(ctx context.Context, staffID, studentID int64) error {
	if s == nil || s.store == nil || staffID <= 0 || studentID <= 0 {
		return models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, staffID, "administrator", "curator"); err != nil {
		return err
	}
	store, ok := s.store.(staffStudentAccessStore)
	if !ok {
		return models.ErrInvalidState
	}
	return store.CanStaffAccessStudent(ctx, staffID, studentID)
}


type staffDashboardIdentityStore interface {
	GetDashboardIdentityStatistics(context.Context, int64, string, int) (models.DashboardIdentitySnapshot, error)
}

func (s *StaffManagementService) DashboardIdentityStatistics(ctx context.Context, staffID int64, timezone string, curatorPeriodDays int) (models.DashboardIdentitySnapshot, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return models.DashboardIdentitySnapshot{}, models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, staffID, "administrator", "curator"); err != nil {
		return models.DashboardIdentitySnapshot{}, err
	}
	store, ok := s.store.(staffDashboardIdentityStore)
	if !ok {
		return models.DashboardIdentitySnapshot{}, models.ErrInvalidState
	}

	// Lessons calls this endpoint through the authenticated internal service
	// contract and does not forward the browser's opaque staff-session token.
	// Once Auth has confirmed the current role above, use User's signed
	// least-privilege service context for the aggregate read. Preserve a
	// validated actor context when this method is called from a staff request.
	dashboardCtx := ctx
	if !repository.HasActorRLSContext(ctx) {
		dashboardCtx = repository.WithUserServiceRLSContext(ctx)
	}
	return store.GetDashboardIdentityStatistics(dashboardCtx, staffID, timezone, curatorPeriodDays)
}


// staffAuthorizationIdempotentClient sends the exact caller-persisted command
// identity to Auth. The target revision is supplied from User's durable ledger,
// not recomputed from a potentially newer snapshot during a retry.
type staffAuthorizationIdempotentClient interface {
	GrantStaffRoleWithIdempotencyKey(context.Context, int64, int64, int64, string, string) (authclient.StaffAuthorizationSnapshot, error)
	RevokeStaffRoleWithIdempotencyKey(context.Context, int64, int64, int64, string, string) (authclient.StaffAuthorizationSnapshot, error)
}

type staffAuthorizationCommandStore interface {
	ValidateStaffAuthorizationCommand(context.Context, string, int64, int64, string, string) error
	ReserveStaffAuthorizationCommand(context.Context, string, int64, int64, string, string, int64) (int64, error)
	CompleteStaffAuthorizationCommand(context.Context, string, int64) error
}

// AssignStaffRoleWithIdempotencyKey processes a role grant as a durable
// cross-service command. Auth remains the authority for the role mutation;
// User stores only the retry identity and its original target revision.
func (s *StaffManagementService) AssignStaffRoleWithIdempotencyKey(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, idempotencyKey string,
) error {
	return s.changeStaffRoleWithIdempotencyKey(ctx, actorID, targetID, roleCode, idempotencyKey, "grant")
}

// RevokeStaffRoleWithIdempotencyKey processes a role revoke with the same
// restart-safe replay guarantees as a grant.
func (s *StaffManagementService) RevokeStaffRoleWithIdempotencyKey(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, idempotencyKey string,
) error {
	return s.changeStaffRoleWithIdempotencyKey(ctx, actorID, targetID, roleCode, idempotencyKey, "revoke")
}

func (s *StaffManagementService) changeStaffRoleWithIdempotencyKey(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, idempotencyKey, operation string,
) error {
	if s == nil || s.store == nil || s.auth == nil ||
		actorID <= 0 || targetID <= 0 || actorID == targetID ||
		(roleCode != "administrator" && roleCode != "curator") ||
		(operation != "grant" && operation != "revoke") ||
		len(strings.TrimSpace(idempotencyKey)) != 64 {
		return models.ErrInvalidInput
	}
	if err := requireValidatedStaffActorContext(ctx, actorID); err != nil {
		return err
	}

	// Actor authority and target concurrency are separate checks. In
	// particular, the actor's current revision is never passed as target revision.
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return err
	}

	commands, ok := s.store.(staffAuthorizationCommandStore)
	if !ok {
		return models.ErrInvalidState
	}
	// Reject reuse of an already-bound key before making any target lookup in
	// Auth. The key identifies one command tuple independently of target state.
	if err := commands.ValidateStaffAuthorizationCommand(ctx, idempotencyKey, actorID, targetID, operation, roleCode); err != nil {
		return err
	}

	authz, ok := s.auth.(staffAuthorizationReader)
	if !ok {
		return models.ErrServiceUnavailable
	}
	targetSnapshot, err := authz.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil {
		return err
	}
	if targetSnapshot.StaffID != targetID || targetSnapshot.AuthorizationRevision <= 0 {
		return models.ErrServiceUnavailable
	}
	expectedTargetRevision, err := commands.ReserveStaffAuthorizationCommand(
		ctx, idempotencyKey, actorID, targetID, operation, roleCode,
		targetSnapshot.AuthorizationRevision,
	)
	if err != nil {
		return err
	}
	idempotentAuth, ok := s.auth.(staffAuthorizationIdempotentClient)
	if !ok {
		return models.ErrServiceUnavailable
	}

	var snapshot authclient.StaffAuthorizationSnapshot
	if operation == "grant" {
		snapshot, err = idempotentAuth.GrantStaffRoleWithIdempotencyKey(
			ctx, actorID, expectedTargetRevision, targetID, roleCode, idempotencyKey,
		)
	} else {
		snapshot, err = idempotentAuth.RevokeStaffRoleWithIdempotencyKey(
			ctx, actorID, expectedTargetRevision, targetID, roleCode, idempotencyKey,
		)
	}
	if err != nil {
		// Keep the durable command reservation: the Auth commit may have
		// succeeded even when its HTTP response was lost. Retry must replay it.
		return err
	}
	commandRevisionDelta := snapshot.CommandResultingRevision - expectedTargetRevision
	if snapshot.StaffID != targetID || snapshot.AuthorizationRevision <= 0 ||
		snapshot.CommandResultingRevision <= 0 ||
		commandRevisionDelta < 0 || commandRevisionDelta > 1 ||
		snapshot.AuthorizationRevision < snapshot.CommandResultingRevision {
		return models.ErrServiceUnavailable
	}

	projection, ok := s.store.(staffAuthorizationProjectionWriter)
	if !ok {
		return models.ErrInvalidState
	}
	if err := projection.SyncStaffAuthorizationProjectionWithPermissions(
		ctx, snapshot.StaffID, snapshot.AuthStatus, snapshot.RoleCodes, snapshot.Permissions,
		snapshot.AuthorizationRevision, snapshot.LoginEmail,
	); err != nil {
		return err
	}
	return commands.CompleteStaffAuthorizationCommand(ctx, idempotencyKey, snapshot.CommandResultingRevision)
}
