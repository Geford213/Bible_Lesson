package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
	repository "github.com/Quantum103/Tele_arch/user-service/internal/repo"
	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type staffManagementStoreStub struct {
	StaffManagementStore
	staffProfiles []models.StaffAccountSummary
	actorID int64
	studentID int64
	curatorID int64
	label string
	assignCalls int
	endCalls int
	labelCalls int
	role string
	roleTargetID int64
	roleCalls int
	revokeRoleCalls int
	projectionWrites int
	projectedPermissions []string
	projectedRevision int64
	projectionLostResponseOnce bool
	projectionLostResponseStaffID int64
	profileWrites int
	profileLostResponseOnce bool
	provisioningStates []string
	businessProfile models.StaffAccountSummary
	provisioningErr error
	provisioningLostResponseOnce bool
	provisioningCompleteRaceBeforeRoleAssignedOnce bool
	provisioningKey string
	provisioningState string
	authorizationCommands map[string]staffAuthorizationCommandRecord
	reservationRevisions []int64
	completedCommands map[string]int64
}


type staffAuthorizationCommandRecord struct {
	actorID int64
	targetID int64
	operation string
	roleCode string
	expectedRevision int64
	resultingRevision int64
}

func (s *staffManagementStoreStub) ValidateStaffAuthorizationCommand(
	_ context.Context, key string, actorID, targetID int64, operation, roleCode string,
) error {
	if stored, ok := s.authorizationCommands[key]; ok {
		if stored.actorID != actorID || stored.targetID != targetID ||
			stored.operation != operation || stored.roleCode != roleCode {
			return models.ErrConflict
		}
	}
	return nil
}

func (s *staffManagementStoreStub) ReserveStaffAuthorizationCommand(
	_ context.Context, key string, actorID, targetID int64, operation, roleCode string, observedRevision int64,
) (int64, error) {
	if s.authorizationCommands == nil { s.authorizationCommands = map[string]staffAuthorizationCommandRecord{} }
	s.reservationRevisions = append(s.reservationRevisions, observedRevision)
	if stored, ok := s.authorizationCommands[key]; ok {
		if stored.actorID != actorID || stored.targetID != targetID ||
			stored.operation != operation || stored.roleCode != roleCode {
			return 0, models.ErrConflict
		}
		return stored.expectedRevision, nil
	}
	s.authorizationCommands[key] = staffAuthorizationCommandRecord{
		actorID: actorID, targetID: targetID, operation: operation,
		roleCode: roleCode, expectedRevision: observedRevision,
	}
	return observedRevision, nil
}

func (s *staffManagementStoreStub) CompleteStaffAuthorizationCommand(_ context.Context, key string, resultingRevision int64) error {
	if _, ok := s.authorizationCommands[key]; !ok {
		return models.ErrNotFound
	}
	if s.completedCommands == nil {
		s.completedCommands = map[string]int64{}
	}
	if stored, ok := s.completedCommands[key]; ok {
		if stored != resultingRevision {
			return models.ErrConflict
		}
		return nil
	}
	command := s.authorizationCommands[key]
	if delta := resultingRevision - command.expectedRevision; delta < 0 || delta > 1 {
		return models.ErrConflict
	}
	s.completedCommands[key] = resultingRevision
	return nil
}

func (s *staffManagementStoreStub) ListStaffAccounts(_ context.Context, actorID int64) ([]models.StaffAccountSummary, error) {
	s.actorID = actorID
	return append([]models.StaffAccountSummary(nil), s.staffProfiles...), nil
}

func (s *staffManagementStoreStub) AssignStudentCurator(_ context.Context, actorID, studentID, curatorID int64) error {
	s.actorID, s.studentID, s.curatorID = actorID, studentID, curatorID
	s.assignCalls++
	return nil
}

func (s *staffManagementStoreStub) EndStudentCuratorAssignment(_ context.Context, actorID, studentID int64) error {
	s.actorID, s.studentID = actorID, studentID
	s.endCalls++
	return nil
}

func (s *staffManagementStoreStub) SetStudentLabel(_ context.Context, actorID, studentID int64, label string) error {
	s.actorID, s.studentID, s.label = actorID, studentID, label
	s.labelCalls++
	return nil
}

func (s *staffManagementStoreStub) AssignStaffRole(_ context.Context, actorID, targetID int64, role string) error {
	s.actorID, s.roleTargetID, s.role = actorID, targetID, role
	s.roleCalls++
	return nil
}

func (s *staffManagementStoreStub) RevokeStaffRole(_ context.Context, actorID, targetID int64, role string) error {
	s.actorID, s.roleTargetID, s.role = actorID, targetID, role
	s.revokeRoleCalls++
	return nil
}

func (s *staffManagementStoreStub) EnsureStaffBusinessProfileProjection(_ context.Context, _ int64, _ string) error {
	// Actor projection and newly provisioned target profiles are distinct rows.
	// businessProfile below intentionally tracks only the target of this saga.
	return nil
}

func (s *staffManagementStoreStub) SyncStaffAuthorizationProjection(_ context.Context, _ int64, _ string, _ []string, _ int64, _ string) error {
	s.projectionWrites++
	return nil
}

func (s *staffManagementStoreStub) SyncStaffAuthorizationProjectionWithPermissions(
	ctx context.Context, staffID int64, status string, roles, permissions []string, revision int64, email string,
) error {
	s.projectedPermissions = append([]string(nil), permissions...)
	s.projectedRevision = revision
	if err := s.SyncStaffAuthorizationProjection(ctx, staffID, status, roles, revision, email); err != nil {
		return err
	}
	if s.projectionLostResponseOnce &&
		(s.projectionLostResponseStaffID == 0 || s.projectionLostResponseStaffID == staffID) {
		s.projectionLostResponseOnce = false
		// Model a committed projection update whose response was lost.
		return errors.New("simulated lost User authorization projection response")
	}
	return nil
}

func (s *staffManagementStoreStub) CreateStaffBusinessProfile(_ context.Context, actorID, staffID int64, displayName, key string) (models.StaffAccountSummary, error) {
	s.profileWrites++
	if s.provisioningKey != "" && s.provisioningKey != key {
		return models.StaffAccountSummary{}, models.ErrConflict
	}
	if s.businessProfile.ID == 0 {
		s.businessProfile = models.StaffAccountSummary{ID: staffID, DisplayName: displayName, AccountStatus: "pending"}
		s.provisioningKey = key
		s.provisioningState = "pending"
	}
	if s.businessProfile.ID != staffID || s.businessProfile.DisplayName != displayName {
		return models.StaffAccountSummary{}, models.ErrConflict
	}
	s.actorID = actorID
	if s.profileLostResponseOnce {
		s.profileLostResponseOnce = false
		// Model a committed profile INSERT whose response was lost.
		return models.StaffAccountSummary{}, errors.New("simulated lost User profile response")
	}
	return s.businessProfile, nil
}

func (s *staffManagementStoreStub) GetStaffBusinessProvisioningState(_ context.Context, staffID int64, key string) (string, error) {
	if s.businessProfile.ID != staffID || s.provisioningKey != key {
		return "", models.ErrConflict
	}
	return s.provisioningState, nil
}

func (s *staffManagementStoreStub) SetStaffBusinessProvisioningState(_ context.Context, _ int64, _, state string) error {
	s.provisioningStates = append(s.provisioningStates, state)
	if s.provisioningErr != nil { return s.provisioningErr }
	if s.provisioningState == "active" && state != "active" { return models.ErrConflict }
	if state == "role_assigned" && s.provisioningCompleteRaceBeforeRoleAssignedOnce {
		s.provisioningCompleteRaceBeforeRoleAssignedOnce = false
		// Simulate another request with the same operation key completing the saga
		// after this request's earlier state read but before its intermediate write.
		s.provisioningState = "active"
		return models.ErrConflict
	}
	s.provisioningState = state
	if state == "active" && s.provisioningLostResponseOnce {
		s.provisioningLostResponseOnce = false
		// Model a committed final transition whose response was lost.
		return errors.New("simulated lost User provisioning-state response")
	}
	return nil
}

type staffAccountAuthStub struct {
	StaffAccountAuth
	snapshots map[int64]authclient.StaffAuthorizationSnapshot
	provisionCalls int
	displayName string
	email string
	provision authclient.StaffAccountProvision
	provisionErr error
	provisionIdempotencyKey string
	provisionActorID int64
	provisionRoleCode string
	provisionIdempotencyKeys []string
	provisionDisplayName string
	provisionEmail string
	provisionLostResponseOnce bool
	grantExpectedRevisions []int64
	revokeExpectedRevisions []int64
	grantTargets []int64
	revokeTargets []int64
	grantIdempotencyKeys []string
	revokeIdempotencyKeys []string
	grantIdempotencyCommands map[string]staffAuthorizationCommandRecord
	grantLostResponseOnce bool
	revokeIdempotencyCommands map[string]staffAuthorizationCommandRecord
	revokeLostResponseOnce bool
	statusActor int64
	statusTarget int64
	status string
	statusErr error
	statusLostResponseOnce bool
	statusCalls int
	directoryAccounts []authclient.StaffManagementAccount
	directoryActorID int64
	directoryErr error
	activationCalls int
	activationKey string
	activationActorID int64
	activationTargetID int64
	activationCompleted bool
	resetPasswordActor int64
	resetPasswordTarget int64
	resetPasswordKey string
	resetPassword string
	mfaActor int64
	mfaTarget int64
	mfaSession string
	mfaPassword string
	mfaCode string
	mfaEmail string
	mfaReason string
}

func (s *staffAccountAuthStub) ListStaffManagementAccounts(_ context.Context, actorID int64) ([]authclient.StaffManagementAccount, error) {
	s.directoryActorID = actorID
	if s.directoryErr != nil {
		return nil, s.directoryErr
	}
	if s.directoryAccounts != nil {
		return append([]authclient.StaffManagementAccount(nil), s.directoryAccounts...), nil
	}
	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	accounts := make([]authclient.StaffManagementAccount, 0, len(s.snapshots))
	for staffID, snapshot := range s.snapshots {
		accounts = append(accounts, authclient.StaffManagementAccount{
			StaffID: staffID,
			Email: snapshot.LoginEmail,
			AccountStatus: snapshot.AuthStatus,
			MustChangePassword: true,
			MFAEnabled: false,
			Roles: append([]string(nil), snapshot.RoleCodes...),
			CreatedAt: createdAt,
		})
	}
	return accounts, nil
}

func (s *staffAccountAuthStub) GetStaffAuthorizationSnapshot(_ context.Context, staffID int64) (authclient.StaffAuthorizationSnapshot, error) {
	snapshot, ok := s.snapshots[staffID]
	if !ok {
		return authclient.StaffAuthorizationSnapshot{}, models.ErrNotFound
	}
	snapshot.RoleCodes = append([]string(nil), snapshot.RoleCodes...)
	return snapshot, nil
}

func (s *staffAccountAuthStub) GrantStaffRole(_ context.Context, _ int64, expectedRevision, targetID int64, roleCode string) (authclient.StaffAuthorizationSnapshot, error) {
	s.grantExpectedRevisions = append(s.grantExpectedRevisions, expectedRevision)
	s.grantTargets = append(s.grantTargets, targetID)
	snapshot, ok := s.snapshots[targetID]
	if !ok {
		return authclient.StaffAuthorizationSnapshot{}, models.ErrNotFound
	}
	for _, existing := range snapshot.RoleCodes {
		if existing == roleCode {
			return snapshot, nil
		}
	}
	snapshot.RoleCodes = append(snapshot.RoleCodes, roleCode)
	snapshot.AuthorizationRevision++
	s.snapshots[targetID] = snapshot
	return snapshot, nil
}


func (s *staffAccountAuthStub) GrantStaffRoleWithIdempotencyKey(
	ctx context.Context, actorID, expectedRevision, targetID int64, roleCode, key string,
) (authclient.StaffAuthorizationSnapshot, error) {
	s.grantIdempotencyKeys = append(s.grantIdempotencyKeys, key)
	if s.grantIdempotencyCommands == nil { s.grantIdempotencyCommands = map[string]staffAuthorizationCommandRecord{} }
	if existing, ok := s.grantIdempotencyCommands[key]; ok {
		if existing.actorID != actorID || existing.targetID != targetID ||
			existing.expectedRevision != expectedRevision || existing.roleCode != roleCode ||
			existing.operation != "grant" {
			return authclient.StaffAuthorizationSnapshot{}, models.ErrConflict
		}
		s.grantExpectedRevisions = append(s.grantExpectedRevisions, expectedRevision)
		s.grantTargets = append(s.grantTargets, targetID)
		snapshot, err := s.GetStaffAuthorizationSnapshot(ctx, targetID)
		snapshot.CommandResultingRevision = existing.resultingRevision
		return snapshot, err
	}
	command := staffAuthorizationCommandRecord{
		actorID: actorID, targetID: targetID, operation: "grant",
		roleCode: roleCode, expectedRevision: expectedRevision,
	}
	s.grantIdempotencyCommands[key] = command
	snapshot, err := s.GrantStaffRole(ctx, actorID, expectedRevision, targetID, roleCode)
	if err != nil { return snapshot, err }
	command.resultingRevision = snapshot.AuthorizationRevision
	s.grantIdempotencyCommands[key] = command
	snapshot.CommandResultingRevision = command.resultingRevision
	if s.grantLostResponseOnce {
		s.grantLostResponseOnce = false
		return authclient.StaffAuthorizationSnapshot{}, authclient.ErrUnavailable
	}
	return snapshot, nil
}

func (s *staffAccountAuthStub) RevokeStaffRoleWithIdempotencyKey(
	ctx context.Context, actorID, expectedRevision, targetID int64, roleCode, key string,
) (authclient.StaffAuthorizationSnapshot, error) {
	s.revokeIdempotencyKeys = append(s.revokeIdempotencyKeys, key)
	if s.revokeIdempotencyCommands == nil {
		s.revokeIdempotencyCommands = map[string]staffAuthorizationCommandRecord{}
	}
	if existing, ok := s.revokeIdempotencyCommands[key]; ok {
		if existing.actorID != actorID || existing.targetID != targetID ||
			existing.expectedRevision != expectedRevision || existing.roleCode != roleCode ||
			existing.operation != "revoke" {
			return authclient.StaffAuthorizationSnapshot{}, models.ErrConflict
		}
		s.revokeExpectedRevisions = append(s.revokeExpectedRevisions, expectedRevision)
		s.revokeTargets = append(s.revokeTargets, targetID)
		snapshot, err := s.GetStaffAuthorizationSnapshot(ctx, targetID)
		snapshot.CommandResultingRevision = existing.resultingRevision
		return snapshot, err
	}
	command := staffAuthorizationCommandRecord{
		actorID: actorID, targetID: targetID, operation: "revoke",
		roleCode: roleCode, expectedRevision: expectedRevision,
	}
	s.revokeIdempotencyCommands[key] = command
	snapshot, err := s.RevokeStaffRole(ctx, actorID, expectedRevision, targetID, roleCode)
	if err != nil {
		return snapshot, err
	}
	command.resultingRevision = snapshot.AuthorizationRevision
	s.revokeIdempotencyCommands[key] = command
	snapshot.CommandResultingRevision = command.resultingRevision
	if s.revokeLostResponseOnce {
		s.revokeLostResponseOnce = false
		return authclient.StaffAuthorizationSnapshot{}, authclient.ErrUnavailable
	}
	return snapshot, nil
}

func (s *staffAccountAuthStub) RevokeStaffRole(_ context.Context, _ int64, expectedRevision, targetID int64, roleCode string) (authclient.StaffAuthorizationSnapshot, error) {
	s.revokeExpectedRevisions = append(s.revokeExpectedRevisions, expectedRevision)
	s.revokeTargets = append(s.revokeTargets, targetID)
	snapshot, ok := s.snapshots[targetID]
	if !ok {
		return authclient.StaffAuthorizationSnapshot{}, models.ErrNotFound
	}
	roles := make([]string, 0, len(snapshot.RoleCodes))
	for _, existing := range snapshot.RoleCodes {
		if existing != roleCode {
			roles = append(roles, existing)
		}
	}
	if len(roles) != len(snapshot.RoleCodes) {
		snapshot.RoleCodes = roles
		snapshot.AuthorizationRevision++
	}
	s.snapshots[targetID] = snapshot
	return snapshot, nil
}

func (s *staffAccountAuthStub) ProvisionStaffAccount(_ context.Context, displayName, email string) (authclient.StaffAccountProvision, error) {
	s.provisionCalls++
	s.displayName, s.email = displayName, email
	if s.provisionErr != nil { return authclient.StaffAccountProvision{}, s.provisionErr }
	return s.provision, nil
}

func (s *staffAccountAuthStub) ProvisionStaffAccountWithIdempotencyKey(
	_ context.Context, actorID int64, displayName, email, roleCode, key string,
) (authclient.StaffAccountProvision, error) {
	s.provisionCalls++
	s.provisionIdempotencyKeys = append(s.provisionIdempotencyKeys, key)
	if s.provisionErr != nil { return authclient.StaffAccountProvision{}, s.provisionErr }
	if s.provisionIdempotencyKey != "" {
		if s.provisionIdempotencyKey != key || s.provisionActorID != actorID ||
			s.provisionDisplayName != displayName || s.provisionEmail != email || s.provisionRoleCode != roleCode {
			return authclient.StaffAccountProvision{}, models.ErrConflict
		}
		s.displayName, s.email = displayName, email
		return s.provision, nil
	}
	s.provisionIdempotencyKey = key
	s.provisionActorID, s.provisionRoleCode = actorID, roleCode
	s.provisionDisplayName, s.provisionEmail = displayName, email
	s.displayName, s.email = displayName, email
	if s.provisionLostResponseOnce {
		s.provisionLostResponseOnce = false
		return authclient.StaffAccountProvision{}, authclient.ErrUnavailable
	}
	return s.provision, nil
}



func (s *staffAccountAuthStub) ActivateStaffAccountForProvisioning(
	_ context.Context, actorID, targetID int64, key string,
) (bool, error) {
	s.activationCalls++
	if s.activationKey != "" {
		if s.activationKey != key || s.activationActorID != actorID || s.activationTargetID != targetID {
			return false, models.ErrConflict
		}
		if s.activationCompleted {
			return true, nil
		}
	}
	s.activationKey, s.activationActorID, s.activationTargetID = key, actorID, targetID
	s.statusActor, s.statusTarget, s.status = actorID, targetID, "active"
	if s.statusErr != nil { return false, s.statusErr }
	snapshot := s.snapshots[targetID]
	if snapshot.AuthStatus != "active" {
		snapshot.AuthStatus = "active"
		snapshot.AuthorizationRevision++
		s.snapshots[targetID] = snapshot
	}
	s.activationCompleted = true
	if s.statusLostResponseOnce {
		s.statusLostResponseOnce = false
		return false, authclient.ErrUnavailable
	}
	return true, nil
}

func (s *staffAccountAuthStub) SetStaffAccountStatus(_ context.Context, actorID, targetID int64, status string) error {
	s.statusCalls++
	s.statusActor, s.statusTarget, s.status = actorID, targetID, status
	if s.statusErr != nil { return s.statusErr }
	snapshot := s.snapshots[targetID]
	snapshot.AuthStatus = status
	snapshot.AuthorizationRevision++
	s.snapshots[targetID] = snapshot
	if s.statusLostResponseOnce {
		s.statusLostResponseOnce = false
		return authclient.ErrUnavailable
	}
	return nil
}

func (s *staffAccountAuthStub) ResetStaffPasswordWithIdempotencyKey(_ context.Context, actorID, targetID int64, key string) (string, error) {
	s.resetPasswordActor, s.resetPasswordTarget, s.resetPasswordKey = actorID, targetID, key
	return "temporary-password", nil
}

func (s *staffAccountAuthStub) ResetStaffMFAByAdmin(_ context.Context, actorID, targetID int64, session, password, code, email, reason string) error {
	s.mfaActor, s.mfaTarget = actorID, targetID
	s.mfaSession, s.mfaPassword, s.mfaCode, s.mfaEmail, s.mfaReason = session, password, code, email, reason
	return nil
}

func newStaffManagementAuthStub(snapshots ...authclient.StaffAuthorizationSnapshot) *staffAccountAuthStub {
	byID := make(map[int64]authclient.StaffAuthorizationSnapshot, len(snapshots))
	for _, snapshot := range snapshots {
		byID[snapshot.StaffID] = snapshot
	}
	return &staffAccountAuthStub{snapshots: byID}
}

func TestStaffManagementRequiresCurrentAuthForCuratorAndStudentOperations(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 42, AuthStatus: "active", RoleCodes: []string{"curator"}, AuthorizationRevision: 3},
	)
	management := NewStaffManagementServiceWithAuth(store, auth)

	if err := management.AssignCurator(context.Background(), 7, 21, 42); err != nil {
		t.Fatalf("AssignCurator() error = %v", err)
	}
	if store.assignCalls != 1 || store.actorID != 7 || store.studentID != 21 || store.curatorID != 42 {
		t.Fatalf("curator assignment was not forwarded: %+v", store)
	}

	if err := management.EndCuratorAssignment(context.Background(), 7, 21); err != nil {
		t.Fatalf("EndCuratorAssignment() error = %v", err)
	}
	if store.endCalls != 1 || store.actorID != 7 || store.studentID != 21 {
		t.Fatalf("curator unassignment was not forwarded: %+v", store)
	}

	if err := management.SetStudentLabel(context.Background(), 7, 21, "priority"); err != nil {
		t.Fatalf("SetStudentLabel() error = %v", err)
	}
	if store.labelCalls != 1 || store.actorID != 7 || store.studentID != 21 || store.label != "priority" {
		t.Fatalf("student label was not forwarded: %+v", store)
	}
}

func TestStaffManagementRoleMutationsUseTargetAuthorizationRevision(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 5, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 9, AuthStatus: "active", RoleCodes: []string{"curator"}, AuthorizationRevision: 2},
	)
	management := NewStaffManagementServiceWithAuth(store, auth)
	actorCtx := repository.WithActorRLS(context.Background(), 5, 11, "validated-session-for-staff-5")

	if err := management.AssignStaffRole(actorCtx, 5, 9, "administrator"); err != nil {
		t.Fatalf("AssignStaffRole() error = %v", err)
	}
	if !reflect.DeepEqual(auth.grantExpectedRevisions, []int64{2}) || !reflect.DeepEqual(auth.grantTargets, []int64{9}) {
		t.Fatalf("grant must use target revision 2, not actor revision 11: %+v", auth)
	}

	if err := management.RevokeStaffRole(actorCtx, 5, 9, "administrator"); err != nil {
		t.Fatalf("RevokeStaffRole() error = %v", err)
	}
	if !reflect.DeepEqual(auth.revokeExpectedRevisions, []int64{3}) || !reflect.DeepEqual(auth.revokeTargets, []int64{9}) {
		t.Fatalf("revoke must use the refreshed target revision 3: %+v", auth)
	}
}

func TestCreateStaffAccountUsesProvisionedTargetRevisionAndActivatesAfterGrant(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 31, AuthStatus: "inactive", AuthorizationRevision: 1, LoginEmail: "curator@example.com"},
	)
	auth.provision = authclient.StaffAccountProvision{
		StaffID: 31, TemporaryPassword: "one-time-password", AccountStatus: "inactive",
	}
	management := NewStaffManagementServiceWithAuth(store, auth)

	actorCtx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")
	created, err := management.CreateStaffAccount(actorCtx, 7, " Curator ", " CURATOR@Example.com ", "curator")
	if err != nil {
		t.Fatalf("CreateStaffAccount() error = %v", err)
	}
	if auth.provisionCalls != 1 || auth.displayName != "Curator" || auth.email != "curator@example.com" {
		t.Fatalf("Auth provisioning was not called with normalized fields: %+v", auth)
	}
	if !reflect.DeepEqual(auth.grantExpectedRevisions, []int64{1}) || !reflect.DeepEqual(auth.grantTargets, []int64{31}) {
		t.Fatalf("initial role grant must use the provisioned account revision 1: %+v", auth)
	}
	if auth.statusActor != 7 || auth.statusTarget != 31 || auth.status != "active" {
		t.Fatalf("Auth account activation did not follow successful role grant: %+v", auth)
	}
	if !reflect.DeepEqual(store.provisioningStates, []string{"role_assigned", "active"}) {
		t.Fatalf("unexpected User provisioning transitions: %v", store.provisioningStates)
	}
	if created.Account.ID != 31 || created.Account.AccountStatus != "active" ||
		created.TemporaryPassword != "one-time-password" {
		t.Fatalf("unexpected public account result: %+v", created)
	}
}

func TestCreateStaffAccountDoesNotReturnTemporaryPasswordWhenAuthActivationFails(t *testing.T) {
	activationErr := errors.New("Auth activation failed")
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 31, AuthStatus: "inactive", AuthorizationRevision: 1},
	)
	auth.provision = authclient.StaffAccountProvision{
		StaffID: 31, TemporaryPassword: "one-time-password", AccountStatus: "inactive",
	}
	auth.statusErr = activationErr
	management := NewStaffManagementServiceWithAuth(store, auth)

	actorCtx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")
	created, err := management.CreateStaffAccount(actorCtx, 7, "Curator", "curator@example.com", "curator")
	if !errors.Is(err, activationErr) {
		t.Fatalf("CreateStaffAccount() error = %v, want activation error", err)
	}
	if created.TemporaryPassword != "" || created.Account.ID != 0 {
		t.Fatalf("temporary password/account escaped failed activation: %+v", created)
	}
}

func TestStaffAccountLifecycleDelegatesToAuthAndRejectsSelfMutation(t *testing.T) {
	auth := newStaffManagementAuthStub()
	management := NewStaffManagementServiceWithAuth(&staffManagementStoreStub{}, auth)

	if err := management.SetAccountStatus(context.Background(), 7, 9, "inactive"); err != nil {
		t.Fatalf("SetAccountStatus() error = %v", err)
	}
	if auth.statusActor != 7 || auth.statusTarget != 9 || auth.status != "inactive" {
		t.Fatalf("account status operation not delegated: %+v", auth)
	}
	if err := management.SetAccountStatus(context.Background(), 7, 7, "inactive"); !errors.Is(err, models.ErrInvalidInput) {
		t.Fatalf("self-deactivation error = %v, want invalid input", err)
	}

	password, err := management.ResetPassword(context.Background(), 7, 9, strings.Repeat("a", 64))
	if err != nil || password != "temporary-password" || auth.resetPasswordActor != 7 || auth.resetPasswordTarget != 9 || auth.resetPasswordKey != strings.Repeat("a", 64) {
		t.Fatalf("ResetPassword() = (%q, %v), delegation = %+v", password, err, auth)
	}
	if _, err := management.ResetPassword(context.Background(), 7, 7, strings.Repeat("a", 64)); !errors.Is(err, models.ErrInvalidInput) {
		t.Fatalf("self password reset error = %v, want invalid input", err)
	}

	if err := management.ResetStaffMFA(context.Background(), 7, 9, "session", "CurrentPass123", "123456", "admin@example.com", "staff recovery"); err != nil {
		t.Fatalf("ResetStaffMFA() error = %v", err)
	}
	if auth.mfaActor != 7 || auth.mfaTarget != 9 || auth.mfaSession != "session" ||
		auth.mfaPassword != "CurrentPass123" || auth.mfaCode != "123456" ||
		auth.mfaEmail != "admin@example.com" || auth.mfaReason != "staff recovery" {
		t.Fatalf("MFA reset delegation changed arguments: %+v", auth)
	}
	if err := management.ResetStaffMFA(context.Background(), 7, 7, "session", "pass", "123456", "admin@example.com", "reason"); !errors.Is(err, models.ErrInvalidInput) {
		t.Fatalf("self MFA reset error = %v, want invalid input", err)
	}
}


func TestStaffRoleCommandReplaysSameTargetRevisionAfterAmbiguousAuthCommit(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 5, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 9, AuthStatus: "active", AuthorizationRevision: 2},
	)
	auth.grantLostResponseOnce = true
	management := NewStaffManagementServiceWithAuth(store, auth)
	key := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	actorCtx := repository.WithActorRLS(context.Background(), 5, 11, "validated-session-for-staff-5")
	if err := management.AssignStaffRoleWithIdempotencyKey(actorCtx, 5, 9, "curator", key); !errors.Is(err, authclient.ErrUnavailable) {
		t.Fatalf("first grant error = %v, want simulated ambiguous HTTP result", err)
	}
	if auth.snapshots[9].AuthorizationRevision != 3 || !reflect.DeepEqual(auth.snapshots[9].RoleCodes, []string{"curator"}) {
		t.Fatalf("Auth mutation did not commit before simulated lost response: %+v", auth.snapshots[9])
	}

	// A later command revokes the role and advances the current snapshot to 4.
	// Replaying the original grant still succeeds with command result revision 3,
	// while User must project the newer current snapshot (revision 4).
	snapshot := auth.snapshots[9]
	snapshot.AuthorizationRevision = 4
	snapshot.RoleCodes = []string{}
	auth.snapshots[9] = snapshot
	if err := management.AssignStaffRoleWithIdempotencyKey(actorCtx, 5, 9, "curator", key); err != nil {
		t.Fatalf("replayed grant error = %v", err)
	}
	if !reflect.DeepEqual(store.reservationRevisions, []int64{2, 4}) {
		t.Fatalf("retry should observe newer target revision before reservation lookup: %v", store.reservationRevisions)
	}
	if !reflect.DeepEqual(auth.grantIdempotencyKeys, []string{key, key}) ||
		!reflect.DeepEqual(auth.grantExpectedRevisions, []int64{2, 2}) {
		t.Fatalf("Auth retry did not reuse stable command identity and original target revision: keys=%v revisions=%v",
			auth.grantIdempotencyKeys, auth.grantExpectedRevisions)
	}
	if got := store.completedCommands[key]; got != 3 {
		t.Fatalf("durable User command result revision = %d, want 3", got)
	}
	if store.projectedRevision != 4 {
		t.Fatalf("User projection must use the current target revision 4, got %d", store.projectedRevision)
	}

	if err := management.AssignStaffRoleWithIdempotencyKey(actorCtx, 5, 10, "curator", key); !errors.Is(err, models.ErrConflict) {
		t.Fatalf("reusing idempotency key for a different target error = %v, want conflict", err)
	}
}


func TestStaffRoleRevokeReplaysSameTargetRevisionAfterAmbiguousAuthCommit(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 5, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 9, AuthStatus: "active", RoleCodes: []string{"curator"}, AuthorizationRevision: 2},
	)
	auth.revokeLostResponseOnce = true
	management := NewStaffManagementServiceWithAuth(store, auth)
	key := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

	actorCtx := repository.WithActorRLS(context.Background(), 5, 11, "validated-session-for-staff-5")
	if err := management.RevokeStaffRoleWithIdempotencyKey(actorCtx, 5, 9, "curator", key); !errors.Is(err, authclient.ErrUnavailable) {
		t.Fatalf("first revoke error = %v, want simulated ambiguous HTTP result", err)
	}
	if auth.snapshots[9].AuthorizationRevision != 3 || len(auth.snapshots[9].RoleCodes) != 0 {
		t.Fatalf("Auth revoke did not commit before simulated lost response: %+v", auth.snapshots[9])
	}

	// A later command grants the role again; the old revoke key must replay
	// its immutable command result while projection reflects the newer snapshot.
	snapshot := auth.snapshots[9]
	snapshot.AuthorizationRevision = 4
	snapshot.RoleCodes = []string{"curator"}
	auth.snapshots[9] = snapshot
	if err := management.RevokeStaffRoleWithIdempotencyKey(actorCtx, 5, 9, "curator", key); err != nil {
		t.Fatalf("replayed revoke error = %v", err)
	}
	if !reflect.DeepEqual(store.reservationRevisions, []int64{2, 4}) {
		t.Fatalf("retry should observe newer target revision before reservation lookup: %v", store.reservationRevisions)
	}
	if !reflect.DeepEqual(auth.revokeIdempotencyKeys, []string{key, key}) ||
		!reflect.DeepEqual(auth.revokeExpectedRevisions, []int64{2, 2}) {
		t.Fatalf("Auth retry did not reuse stable command identity and original target revision: keys=%v revisions=%v",
			auth.revokeIdempotencyKeys, auth.revokeExpectedRevisions)
	}
	if got := store.completedCommands[key]; got != 3 {
		t.Fatalf("durable User command result revision = %d, want 3", got)
	}
	if store.projectedRevision != 4 {
		t.Fatalf("User projection must use the current target revision 4, got %d", store.projectedRevision)
	}
}



func TestStaffRoleMutationRequiresValidatedActorContext(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 5, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 9, AuthStatus: "active", AuthorizationRevision: 2},
	)
	management := NewStaffManagementServiceWithAuth(store, auth)
	key := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

	if err := management.AssignStaffRoleWithIdempotencyKey(context.Background(), 5, 9, "curator", key); !errors.Is(err, models.ErrUnauthorized) {
		t.Fatalf("grant without Auth-validated actor context error = %v, want unauthorized", err)
	}
	if err := management.RevokeStaffRoleWithIdempotencyKey(context.Background(), 5, 9, "curator", key); !errors.Is(err, models.ErrUnauthorized) {
		t.Fatalf("revoke without Auth-validated actor context error = %v, want unauthorized", err)
	}
	if err := management.AssignStaffRole(context.Background(), 5, 9, "curator"); !errors.Is(err, models.ErrUnauthorized) {
		t.Fatalf("legacy grant without Auth-validated actor context error = %v, want unauthorized", err)
	}
	if err := management.RevokeStaffRole(context.Background(), 5, 9, "curator"); !errors.Is(err, models.ErrUnauthorized) {
		t.Fatalf("legacy revoke without Auth-validated actor context error = %v, want unauthorized", err)
	}
	if len(store.reservationRevisions) != 0 || len(store.authorizationCommands) != 0 {
		t.Fatalf("role mutation reserved a command without actor context: %+v", store)
	}
}

func TestStaffManagementRejectsActorArgumentDifferentFromValidatedRLSIdentity(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 9, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 4},
	)
	management := NewStaffManagementServiceWithAuth(store, auth)
	ctx := repository.WithActorRLS(context.Background(), 5, 11, "validated-session-for-staff-5")
	key := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	if err := management.AssignStaffRoleWithIdempotencyKey(ctx, 9, 12, "curator", key); !errors.Is(err, models.ErrUnauthorized) {
		t.Fatalf("mismatched actor ID error = %v, want unauthorized", err)
	}
	if len(store.reservationRevisions) != 0 || len(store.authorizationCommands) != 0 {
		t.Fatalf("mismatched actor was allowed to reserve a role command: %+v", store)
	}
}


func TestStaffManagementRejectsMalformedActorRLSContextInsteadOfTreatingItAsService(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 9, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 4},
	)
	management := NewStaffManagementServiceWithAuth(store, auth)
	ctx := repository.WithActorRLS(context.Background(), 0, 0)
	key := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	if err := management.AssignStaffRoleWithIdempotencyKey(ctx, 9, 12, "curator", key); !errors.Is(err, models.ErrUnauthorized) {
		t.Fatalf("malformed actor context error = %v, want unauthorized", err)
	}
	if len(store.reservationRevisions) != 0 || len(store.authorizationCommands) != 0 {
		t.Fatalf("malformed actor context was treated as trusted service context: %+v", store)
	}
}


// A committed but unacknowledged provisioning request must replay the same
// Auth identity and continue from the existing User saga without duplication.
func TestCreateStaffAccountResumesAfterLostProvisionAndActivationResponses(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 31, AuthStatus: "inactive", AuthorizationRevision: 1, LoginEmail: "curator@example.com"},
	)
	auth.provision = authclient.StaffAccountProvision{StaffID: 31, TemporaryPassword: "same-temporary-password", AccountStatus: "inactive"}
	auth.provisionLostResponseOnce = true
	auth.statusLostResponseOnce = true
	management := NewStaffManagementServiceWithAuth(store, auth)
	ctx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")
	key := "1111111111111111111111111111111111111111111111111111111111111111"

	if _, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key); !errors.Is(err, authclient.ErrUnavailable) {
		t.Fatalf("first create error = %v, want simulated lost Auth provisioning response", err)
	}
	if store.businessProfile.ID != 0 { t.Fatal("User profile must not be created before Auth provisioning is acknowledged") }

	if _, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key); !errors.Is(err, authclient.ErrUnavailable) {
		t.Fatalf("second create error = %v, want simulated lost activation response", err)
	}
	if store.businessProfile.ID != 31 || store.provisioningState != "role_assigned" || auth.snapshots[31].AuthStatus != "active" {
		t.Fatalf("saga did not retain resumable state after activation committed: profile=%+v state=%q auth=%+v",
			store.businessProfile, store.provisioningState, auth.snapshots[31])
	}

	// Simulate a later administrative deactivation after Auth committed the
	// activation marker, but before User finalized its saga state.
	snapshot := auth.snapshots[31]
	snapshot.AuthStatus = "inactive"
	snapshot.AuthorizationRevision++
	auth.snapshots[31] = snapshot

	created, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key)
	if err != nil { t.Fatalf("resume create: %v", err) }
	if created.Account.ID != 31 || created.Account.AccountStatus != "inactive" ||
		created.TemporaryPassword != "same-temporary-password" ||
		store.businessProfile.ID != 31 || store.provisioningState != "active" {
		t.Fatalf("unexpected resumed result/state: result=%+v profile=%+v state=%q", created, store.businessProfile, store.provisioningState)
	}
	if auth.provisionCalls != 3 || auth.activationCalls != 2 || store.profileWrites != 2 {
		t.Fatalf("retries duplicated provisioning or activation: authProvision=%d activationCalls=%d profileCalls=%d",
			auth.provisionCalls, auth.activationCalls, store.profileWrites)
	}
}

func TestCreateStaffAccountResumesAfterLostResponsesAtEverySagaBoundary(t *testing.T) {
	store := &staffManagementStoreStub{
		profileLostResponseOnce: true,
		projectionLostResponseOnce: true,
		projectionLostResponseStaffID: 31,
		provisioningLostResponseOnce: true,
	}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 31, AuthStatus: "inactive", AuthorizationRevision: 1, LoginEmail: "curator@example.com"},
	)
	auth.provision = authclient.StaffAccountProvision{
		StaffID: 31, TemporaryPassword: "same-temporary-password", AccountStatus: "inactive",
	}
	auth.grantLostResponseOnce = true
	auth.statusLostResponseOnce = true
	management := NewStaffManagementServiceWithAuth(store, auth)
	ctx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")
	key := "4444444444444444444444444444444444444444444444444444444444444444"

	// Attempt 1: Auth committed provisioning, User committed the profile, but
	// the User response was lost. Retry must reuse both durable identities.
	_, firstErr := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key)
	if firstErr == nil {
		t.Fatal("first attempt unexpectedly succeeded after simulated lost profile response")
	}
	if store.businessProfile.ID != 31 || store.provisioningState != "pending" {
		t.Fatalf("profile commit was not retained after first error %v: profile=%+v state=%q", firstErr, store.businessProfile, store.provisioningState)
	}
	// Recreate the service object to model a User Service process restart.
	management = NewStaffManagementServiceWithAuth(store, auth)

	// Attempt 2: Auth committed the initial role grant, but its response was
	// lost. User must keep the same role-command reservation for the next retry.
	if _, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key); !errors.Is(err, authclient.ErrUnavailable) {
		t.Fatalf("second attempt error = %v, want lost Auth role-grant response", err)
	}
	if !reflect.DeepEqual(auth.snapshots[31].RoleCodes, []string{"curator"}) || store.provisioningState != "pending" {
		t.Fatalf("role-grant commit was not retained for replay: snapshot=%+v state=%q", auth.snapshots[31], store.provisioningState)
	}
	management = NewStaffManagementServiceWithAuth(store, auth)

	// Attempt 3: Auth replays the original role command; User commits the
	// authorization projection but loses that response. The command ledger
	// must remain incomplete so the exact Auth result can be replayed again.
	if _, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key); err == nil {
		t.Fatal("third attempt unexpectedly succeeded after simulated projection response loss")
	}
	if store.projectedRevision != 2 || store.provisioningState != "pending" {
		t.Fatalf("projection commit or pending saga state was lost: revision=%d state=%q", store.projectedRevision, store.provisioningState)
	}
	management = NewStaffManagementServiceWithAuth(store, auth)

	// Attempt 4: Role command and projection now recover; Auth commits account
	// activation, but its response is lost.
	if _, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key); !errors.Is(err, authclient.ErrUnavailable) {
		t.Fatalf("fourth attempt error = %v, want lost Auth activation response", err)
	}
	if auth.snapshots[31].AuthStatus != "active" || store.provisioningState != "role_assigned" {
		t.Fatalf("activation commit was not retained for replay: snapshot=%+v state=%q", auth.snapshots[31], store.provisioningState)
	}
	management = NewStaffManagementServiceWithAuth(store, auth)

	// Attempt 5: The Auth activation marker is replayed without reactivation;
	// User commits its final active state but loses the response. The service
	// re-reads the durable state and reconciles the ambiguous commit immediately.
	created, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key)
	if err != nil {
		t.Fatalf("fifth attempt did not reconcile the committed final state: %v", err)
	}
	if store.provisioningState != "active" {
		t.Fatalf("final User state commit was not retained: %q", store.provisioningState)
	}
	if created.Account.ID != 31 || created.Account.AccountStatus != "active" ||
		created.TemporaryPassword != "same-temporary-password" ||
		store.businessProfile.ID != 31 || store.provisioningState != "active" {
		t.Fatalf("unexpected recovered result/state: result=%+v profile=%+v state=%q", created, store.businessProfile, store.provisioningState)
	}
	if auth.provisionCalls != 5 || auth.activationCalls != 2 || store.profileWrites != 5 {
		t.Fatalf("retries duplicated or skipped durable stages: provisions=%d activations=%d profileCalls=%d",
			auth.provisionCalls, auth.activationCalls, store.profileWrites)
	}
	if len(auth.grantIdempotencyKeys) != 4 {
		t.Fatalf("role grant was not replayed through its durable command key: calls=%d keys=%v",
			len(auth.grantIdempotencyKeys), auth.grantIdempotencyKeys)
	}
	for _, gotKey := range auth.grantIdempotencyKeys {
		if gotKey != staffProvisioningRoleCommandKey(key) {
			t.Fatalf("role grant retry changed command identity: got %q", gotKey)
		}
	}
	if store.completedCommands[staffProvisioningRoleCommandKey(key)] <= 0 {
		t.Fatal("User role command ledger was not completed after projection recovery")
	}
	if !store.projectionLostResponseOnce && store.projectedRevision != auth.snapshots[31].AuthorizationRevision {
		t.Fatalf("User projection did not converge to Auth revision: projected=%d auth=%d",
			store.projectedRevision, auth.snapshots[31].AuthorizationRevision)
	}
}

func TestCreateStaffAccountReconcilesConcurrentCompletedStateInsteadOfReturningConflict(t *testing.T) {
	store := &staffManagementStoreStub{provisioningCompleteRaceBeforeRoleAssignedOnce: true}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		// A second request with the same operation key has already granted the
		// curator role and activated this account before our intermediate User write.
		authclient.StaffAuthorizationSnapshot{StaffID: 31, AuthStatus: "active", RoleCodes: []string{"curator"}, AuthorizationRevision: 3, LoginEmail: "curator@example.com"},
	)
	auth.provision = authclient.StaffAccountProvision{
		StaffID: 31, TemporaryPassword: "same-temporary-password", AccountStatus: "inactive",
	}
	management := NewStaffManagementServiceWithAuth(store, auth)
	ctx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")
	key := "5555555555555555555555555555555555555555555555555555555555555555"

	created, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key)
	if err != nil {
		t.Fatalf("concurrent completed operation was not reconciled: %v", err)
	}
	if created.Account.ID != 31 || created.Account.AccountStatus != "active" ||
		created.TemporaryPassword != "same-temporary-password" ||
		store.provisioningState != "active" || auth.activationCalls != 0 {
		t.Fatalf("concurrent completion was not treated as an idempotent success: result=%+v state=%q activationCalls=%d",
			created, store.provisioningState, auth.activationCalls)
	}
}

// Replaying a completed operation must not reverse a later account deactivation.
func TestCreateStaffAccountReplayDoesNotReactivateLaterDisabledStaff(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 31, AuthStatus: "inactive", AuthorizationRevision: 1, LoginEmail: "curator@example.com"},
	)
	auth.provision = authclient.StaffAccountProvision{StaffID: 31, TemporaryPassword: "same-temporary-password", AccountStatus: "inactive"}
	management := NewStaffManagementServiceWithAuth(store, auth)
	ctx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")
	key := "2222222222222222222222222222222222222222222222222222222222222222"

	if _, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key); err != nil {
		t.Fatalf("initial create: %v", err)
	}
	activationCalls := auth.activationCalls
	snapshot := auth.snapshots[31]
	snapshot.AuthStatus = "inactive"
	snapshot.AuthorizationRevision++
	auth.snapshots[31] = snapshot

	created, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key)
	if err != nil { t.Fatalf("completed replay: %v", err) }
	if auth.activationCalls != activationCalls || created.Account.AccountStatus != "inactive" {
		t.Fatalf("completed replay repeated activation or returned stale status: calls=%d/%d result=%+v",
			auth.activationCalls, activationCalls, created.Account)
	}
}

// Reusing one operation key for a different role/payload is a conflict.
func TestCreateStaffAccountRejectsIdempotencyKeyReuseWithDifferentPayload(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"}, AuthorizationRevision: 11},
		authclient.StaffAuthorizationSnapshot{StaffID: 31, AuthStatus: "inactive", AuthorizationRevision: 1, LoginEmail: "curator@example.com"},
	)
	auth.provision = authclient.StaffAccountProvision{StaffID: 31, TemporaryPassword: "same-temporary-password", AccountStatus: "inactive"}
	management := NewStaffManagementServiceWithAuth(store, auth)
	ctx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")
	key := "3333333333333333333333333333333333333333333333333333333333333333"
	if _, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "curator", key); err != nil {
		t.Fatalf("initial create: %v", err)
	}
	if _, err := management.CreateStaffAccountWithIdempotencyKey(ctx, 7, "Curator", "curator@example.com", "administrator", key); !errors.Is(err, models.ErrConflict) {
		t.Fatalf("same key with a different role error = %v, want conflict", err)
	}
}

func TestListStaffAccountsUsesAuthOwnedLifecycleAndMFAState(t *testing.T) {
	createdAt := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	lastReset := createdAt.Add(24 * time.Hour)
	store := &staffManagementStoreStub{
		staffProfiles: []models.StaffAccountSummary{
			{ID: 31, DisplayName: "Curator Profile"},
		},
	}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{
			StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"},
			AuthorizationRevision: 11,
		},
	)
	auth.directoryAccounts = []authclient.StaffManagementAccount{
		{
			StaffID: 31, Email: "curator@example.invalid", AccountStatus: "active",
			MustChangePassword: true, MFAEnabled: true,
			MFALastResetAt: &lastReset, MFALastResetBy: "admin@example.invalid",
			Roles: []string{"curator"}, CreatedAt: createdAt,
		},
		{
			StaffID: 42, Email: "legacy@example.invalid", AccountStatus: "inactive",
			MustChangePassword: false, MFAEnabled: false,
			Roles: []string{"administrator"}, CreatedAt: createdAt.Add(time.Hour),
		},
	}
	management := NewStaffManagementServiceWithAuth(store, auth)
	actorCtx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")

	accounts, err := management.ListStaffAccounts(actorCtx, 7)
	if err != nil {
		t.Fatalf("ListStaffAccounts() error = %v", err)
	}
	if auth.directoryActorID != 7 {
		t.Fatalf("Auth directory actor = %d, want 7", auth.directoryActorID)
	}
	if len(accounts) != 2 {
		t.Fatalf("ListStaffAccounts() returned %d accounts, want all 2 Auth accounts: %#v", len(accounts), accounts)
	}
	first := accounts[0]
	if first.ID != 31 || first.DisplayName != "Curator Profile" ||
		first.Email != "curator@example.invalid" || first.AccountStatus != "active" ||
		!first.MustChangePassword || !first.MFAEnabled ||
		first.MFALastResetAt == nil || !first.MFALastResetAt.Equal(lastReset) ||
		first.MFALastResetBy != "admin@example.invalid" ||
		len(first.Roles) != 1 || first.Roles[0] != "curator" || !first.CreatedAt.Equal(createdAt) {
		t.Fatalf("Auth-owned fields were not merged into the User profile: %#v", first)
	}
	second := accounts[1]
	if second.ID != 42 || second.DisplayName != "Staff 42" ||
		second.AccountStatus != "inactive" || second.MustChangePassword ||
		second.MFAEnabled || len(second.Roles) != 1 || second.Roles[0] != "administrator" {
		t.Fatalf("legacy Auth account without User profile was lost or misrepresented: %#v", second)
	}
}

func TestCreateStaffAccountResponseUsesCurrentAuthOwnedPasswordAndMFAState(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := newStaffManagementAuthStub(
		authclient.StaffAuthorizationSnapshot{
			StaffID: 7, AuthStatus: "active", RoleCodes: []string{"administrator"},
			AuthorizationRevision: 11,
		},
		authclient.StaffAuthorizationSnapshot{
			StaffID: 31, AuthStatus: "inactive", AuthorizationRevision: 1,
			LoginEmail: "curator@example.com",
		},
	)
	auth.provision = authclient.StaffAccountProvision{
		StaffID: 31, TemporaryPassword: "same-temporary-password", AccountStatus: "inactive",
	}
	resetAt := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	auth.directoryAccounts = []authclient.StaffManagementAccount{{
		StaffID: 31, Email: "curator@example.com", AccountStatus: "active",
		MustChangePassword: false, MFAEnabled: true,
		MFALastResetAt: &resetAt, MFALastResetBy: "admin@example.com",
		Roles: []string{"curator"}, CreatedAt: resetAt,
	}}
	management := NewStaffManagementServiceWithAuth(store, auth)
	ctx := repository.WithActorRLS(context.Background(), 7, 11, "validated-session-for-staff-7")
	key := "4444444444444444444444444444444444444444444444444444444444444444"

	created, err := management.CreateStaffAccountWithIdempotencyKey(
		ctx, 7, "Curator", "curator@example.com", "curator", key,
	)
	if err != nil {
		t.Fatalf("create staff account: %v", err)
	}
	account := created.Account
	if account.ID != 31 || account.Email != "curator@example.com" ||
		account.AccountStatus != "active" || account.MustChangePassword ||
		!account.MFAEnabled || account.MFALastResetAt == nil ||
		!account.MFALastResetAt.Equal(resetAt) ||
		account.MFALastResetBy != "admin@example.com" {
		t.Fatalf("create response used stale User defaults instead of Auth metadata: %#v", account)
	}
}

