package service

import (
	"context"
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
	ResetStaffPassword(context.Context, int64, int64) (string, error)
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

type staffBusinessProfileProjectionWriter interface {
	EnsureStaffBusinessProfileProjection(context.Context, int64, string) error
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
	if s == nil || s.store == nil || actorID <= 0 {
		return nil, models.ErrInvalidInput
	}
	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return nil, err
	}
	return s.store.ListStaffAccounts(ctx, actorID)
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
func (s *StaffManagementService) CreateStaffAccount(ctx context.Context, actorID int64, displayName, email, roleCode string) (models.CreatedStaffAccount, error) {
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	roleCode = strings.TrimSpace(roleCode)
	if s == nil || s.store == nil || s.auth == nil ||
		actorID <= 0 || displayName == "" || len(displayName) > 200 ||
		!validStaffEmail(email) || (roleCode != "administrator" && roleCode != "curator") {
		return models.CreatedStaffAccount{}, models.ErrInvalidInput
	}

	if _, err := s.requireCurrentStaffAuthorization(ctx, actorID, "administrator"); err != nil {
		return models.CreatedStaffAccount{}, err
	}
	provisioner, ok := s.store.(interface {
		CreateStaffBusinessProfile(context.Context, int64, int64, string) (models.StaffAccountSummary, error)
		SyncStaffAuthorizationProjectionWithPermissions(context.Context, int64, string, []string, []string, int64, string) error
		SetStaffBusinessProvisioningState(context.Context, int64, string, string) error
	})
	if !ok {
		return models.CreatedStaffAccount{}, models.ErrInvalidState
	}
	authz, ok := s.auth.(interface {
		GrantStaffRole(context.Context, int64, int64, int64, string) (authclient.StaffAuthorizationSnapshot, error)
		GetStaffAuthorizationSnapshot(context.Context, int64) (authclient.StaffAuthorizationSnapshot, error)
	})
	if !ok {
		return models.CreatedStaffAccount{}, models.ErrInvalidState
	}

	// Auth creates only an inactive credential principal. User then persists
	// the separate business profile before requesting the first Auth role.
	provision, err := s.auth.ProvisionStaffAccount(ctx, displayName, email)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	account, err := provisioner.CreateStaffBusinessProfile(ctx, actorID, provision.StaffID, displayName)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	targetSnapshot, err := authz.GetStaffAuthorizationSnapshot(ctx, provision.StaffID)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	if targetSnapshot.StaffID != provision.StaffID || targetSnapshot.AuthorizationRevision <= 0 ||
		targetSnapshot.AuthStatus != "inactive" {
		return models.CreatedStaffAccount{}, models.ErrServiceUnavailable
	}
	snapshot, err := authz.GrantStaffRole(ctx, actorID, targetSnapshot.AuthorizationRevision, provision.StaffID, roleCode)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	if err := provisioner.SyncStaffAuthorizationProjectionWithPermissions(ctx, snapshot.StaffID, snapshot.AuthStatus,
		snapshot.RoleCodes, snapshot.Permissions, snapshot.AuthorizationRevision, snapshot.LoginEmail); err != nil {
		return models.CreatedStaffAccount{}, err
	}
	if err := provisioner.SetStaffBusinessProvisioningState(ctx, provision.StaffID, "pending", "role_assigned"); err != nil {
		return models.CreatedStaffAccount{}, err
	}

	// Auth owns the account's authentication status. Only after the role grant
	// succeeds does User request activation through the Auth API.
	if err := s.auth.SetStaffAccountStatus(ctx, actorID, provision.StaffID, "active"); err != nil {
		return models.CreatedStaffAccount{}, err
	}
	snapshot, err = authz.GetStaffAuthorizationSnapshot(ctx, provision.StaffID)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	if err := provisioner.SyncStaffAuthorizationProjectionWithPermissions(ctx, snapshot.StaffID, snapshot.AuthStatus,
		snapshot.RoleCodes, snapshot.Permissions, snapshot.AuthorizationRevision, snapshot.LoginEmail); err != nil {
		return models.CreatedStaffAccount{}, err
	}
	if err := provisioner.SetStaffBusinessProvisioningState(ctx, provision.StaffID, "active", "active"); err != nil {
		return models.CreatedStaffAccount{}, err
	}

	account.Email = email
	account.AccountStatus = "active"
	account.Roles = append([]string(nil), snapshot.RoleCodes...)
	return models.CreatedStaffAccount{Account: account, TemporaryPassword: provision.TemporaryPassword}, nil
}

func (s *StaffManagementService) SetAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if s == nil || s.auth == nil || actorID <= 0 || targetID <= 0 || actorID == targetID ||
		(status != "active" && status != "inactive") {
		return models.ErrInvalidInput
	}
	return s.auth.SetStaffAccountStatus(ctx, actorID, targetID, status)
}

func (s *StaffManagementService) ResetPassword(ctx context.Context, actorID, targetID int64) (string, error) {
	if s == nil || s.auth == nil || actorID <= 0 || targetID <= 0 || actorID == targetID {
		return "", models.ErrInvalidInput
	}
	return s.auth.ResetStaffPassword(ctx, actorID, targetID)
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
