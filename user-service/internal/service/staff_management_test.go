package service

import (
	"context"
	"errors"
	"testing"

	authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type staffManagementStoreStub struct {
	StaffManagementStore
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
	activatedActorID int64
	activatedStaffID int64
	activatedRole string
	activateErr error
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
func (s *staffManagementStoreStub) ActivateProvisionedStaffAccount(_ context.Context, actorID, staffID int64, role string) (models.StaffAccountSummary, error) {
	s.activatedActorID, s.activatedStaffID, s.activatedRole = actorID, staffID, role
	if s.activateErr != nil {
		return models.StaffAccountSummary{}, s.activateErr
	}
	return models.StaffAccountSummary{
		ID: staffID, DisplayName: "Curator", Email: "curator@example.com",
		AccountStatus: "active", Roles: []string{role},
	}, nil
}

type staffAccountAuthStub struct {
	StaffAccountAuth
	provisionCalls int
	displayName string
	email string
	provision authclient.StaffAccountProvision
	provisionErr error
	resetPasswordActor int64
	resetPasswordTarget int64
	resetPassword string
	statusActor int64
	statusTarget int64
	status string
	mfaActor int64
	mfaTarget int64
	mfaSession string
	mfaPassword string
	mfaCode string
	mfaEmail string
	mfaReason string
}

func (s *staffAccountAuthStub) ProvisionStaffAccount(_ context.Context, displayName, email string) (authclient.StaffAccountProvision, error) {
	s.provisionCalls++
	s.displayName, s.email = displayName, email
	if s.provisionErr != nil {
		return authclient.StaffAccountProvision{}, s.provisionErr
	}
	return s.provision, nil
}
func (s *staffAccountAuthStub) ResetStaffPassword(_ context.Context, actorID, targetID int64) (string, error) {
	s.resetPasswordActor, s.resetPasswordTarget = actorID, targetID
	return "temporary-password", nil
}
func (s *staffAccountAuthStub) SetStaffAccountStatus(_ context.Context, actorID, targetID int64, status string) error {
	s.statusActor, s.statusTarget, s.status = actorID, targetID, status
	return nil
}
func (s *staffAccountAuthStub) ResetStaffMFAByAdmin(_ context.Context, actorID, targetID int64, session, password, code, email, reason string) error {
	s.mfaActor, s.mfaTarget = actorID, targetID
	s.mfaSession, s.mfaPassword, s.mfaCode, s.mfaEmail, s.mfaReason = session, password, code, email, reason
	return nil
}

func TestStaffManagementPreservesCuratorAndStudentOperations(t *testing.T) {
	store := &staffManagementStoreStub{}
	management := NewStaffManagementService(store)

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

func TestStaffManagementPreservesRoleAssignmentOperations(t *testing.T) {
	store := &staffManagementStoreStub{}
	management := NewStaffManagementService(store)

	if err := management.AssignStaffRole(context.Background(), 5, 9, "curator"); err != nil {
		t.Fatalf("AssignStaffRole() error = %v", err)
	}
	if store.roleCalls != 1 || store.actorID != 5 || store.roleTargetID != 9 || store.role != "curator" {
		t.Fatalf("role assignment was not forwarded: %+v", store)
	}

	if err := management.RevokeStaffRole(context.Background(), 5, 9, "curator"); err != nil {
		t.Fatalf("RevokeStaffRole() error = %v", err)
	}
	if store.revokeRoleCalls != 1 || store.actorID != 5 || store.roleTargetID != 9 || store.role != "curator" {
		t.Fatalf("role revocation was not forwarded: %+v", store)
	}
}

func TestCreateStaffAccountKeepsAuthProvisioningAndUserActivationSeparate(t *testing.T) {
	store := &staffManagementStoreStub{}
	auth := &staffAccountAuthStub{
		provision: authclient.StaffAccountProvision{
			StaffID: 31, TemporaryPassword: "one-time-password", AccountStatus: "inactive",
		},
	}
	management := NewStaffManagementServiceWithAuth(store, auth)

	created, err := management.CreateStaffAccount(context.Background(), 7, " Curator ", " CURATOR@Example.com ", "curator")
	if err != nil {
		t.Fatalf("CreateStaffAccount() error = %v", err)
	}
	if auth.provisionCalls != 1 || auth.displayName != "Curator" || auth.email != "curator@example.com" {
		t.Fatalf("Auth provisioning was not called with normalized fields: %+v", auth)
	}
	if store.activatedActorID != 7 || store.activatedStaffID != 31 || store.activatedRole != "curator" {
		t.Fatalf("User activation did not follow Auth provisioning: %+v", store)
	}
	if created.Account.ID != 31 || created.Account.AccountStatus != "active" ||
		created.TemporaryPassword != "one-time-password" {
		t.Fatalf("unexpected public account result: %+v", created)
	}
}

func TestCreateStaffAccountDoesNotReturnTemporaryPasswordWhenActivationFails(t *testing.T) {
	activationErr := errors.New("role activation failed")
	store := &staffManagementStoreStub{activateErr: activationErr}
	auth := &staffAccountAuthStub{
		provision: authclient.StaffAccountProvision{
			StaffID: 31, TemporaryPassword: "one-time-password", AccountStatus: "inactive",
		},
	}
	management := NewStaffManagementServiceWithAuth(store, auth)

	created, err := management.CreateStaffAccount(context.Background(), 7, "Curator", "curator@example.com", "curator")
	if !errors.Is(err, activationErr) {
		t.Fatalf("CreateStaffAccount() error = %v, want activation error", err)
	}
	if created.TemporaryPassword != "" || created.Account.ID != 0 {
		t.Fatalf("temporary password/account escaped failed activation: %+v", created)
	}
}

func TestStaffAccountLifecycleDelegatesToAuthAndRejectsSelfMutation(t *testing.T) {
	auth := &staffAccountAuthStub{}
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

	password, err := management.ResetPassword(context.Background(), 7, 9)
	if err != nil || password != "temporary-password" || auth.resetPasswordActor != 7 || auth.resetPasswordTarget != 9 {
		t.Fatalf("ResetPassword() = (%q, %v), delegation = %+v", password, err, auth)
	}
	if _, err := management.ResetPassword(context.Background(), 7, 7); !errors.Is(err, models.ErrInvalidInput) {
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
