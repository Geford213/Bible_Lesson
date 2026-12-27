package service

import (
	"context"
	"net/mail"
	"strings"

	authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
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

func (s *StaffManagementService) ListStudents(ctx context.Context, actorID int64) ([]models.AdminStudent, error) {
	if s == nil || s.store == nil || actorID <= 0 {
		return nil, models.ErrInvalidInput
	}
	return s.store.ListStudentsForStaff(ctx, actorID)
}

func (s *StaffManagementService) SetStudentLabel(ctx context.Context, actorID, studentID int64, label string) error {
	if s == nil || s.store == nil {
		return models.ErrInvalidState
	}
	return s.store.SetStudentLabel(ctx, actorID, studentID, label)
}

func (s *StaffManagementService) AssignCurator(ctx context.Context, actorID, studentID, curatorID int64) error {
	if s == nil || s.store == nil {
		return models.ErrInvalidState
	}
	return s.store.AssignStudentCurator(ctx, actorID, studentID, curatorID)
}

func (s *StaffManagementService) EndCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if s == nil || s.store == nil {
		return models.ErrInvalidState
	}
	return s.store.EndStudentCuratorAssignment(ctx, actorID, studentID)
}

func (s *StaffManagementService) AssignStaffRole(ctx context.Context, actorID, targetID int64, role string) error {
	if s == nil || s.store == nil {
		return models.ErrInvalidState
	}
	return s.store.AssignStaffRole(ctx, actorID, targetID, role)
}

func (s *StaffManagementService) RevokeStaffRole(ctx context.Context, actorID, targetID int64, role string) error {
	if s == nil || s.store == nil {
		return models.ErrInvalidState
	}
	return s.store.RevokeStaffRole(ctx, actorID, targetID, role)
}

func (s *StaffManagementService) ListStaffAccounts(ctx context.Context, actorID int64) ([]models.StaffAccountSummary, error) {
	if s == nil || s.store == nil || actorID <= 0 {
		return nil, models.ErrInvalidInput
	}
	return s.store.ListStaffAccounts(ctx, actorID)
}

func (s *StaffManagementService) ListStaffAuditEvents(ctx context.Context, actorID int64, limit int, beforeID int64) (models.StaffAuditEventsPage, error) {
	if s == nil || s.store == nil || actorID <= 0 {
		return models.StaffAuditEventsPage{}, models.ErrInvalidInput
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
	provision, err := s.auth.ProvisionStaffAccount(ctx, displayName, email)
	if err != nil {
		return models.CreatedStaffAccount{}, err
	}
	activator, ok := s.store.(interface {
		ActivateProvisionedStaffAccount(context.Context, int64, int64, string) (models.StaffAccountSummary, error)
	})
	if !ok {
		return models.CreatedStaffAccount{}, models.ErrInvalidState
	}
	account, err := activator.ActivateProvisionedStaffAccount(ctx, actorID, provision.StaffID, roleCode)
	if err != nil {
		// Auth deliberately created this account inactive. Do not return or log
		// the one-time password when role assignment/activation fails.
		return models.CreatedStaffAccount{}, err
	}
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
	store, ok := s.store.(staffDashboardIdentityStore)
	if !ok {
		return models.DashboardIdentitySnapshot{}, models.ErrInvalidState
	}
	return store.GetDashboardIdentityStatistics(ctx, staffID, timezone, curatorPeriodDays)
}
