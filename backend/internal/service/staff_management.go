package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type StaffManagementStore interface {
	ListStaffAccounts(context.Context, int64) ([]domain.StaffAccountSummary, error)
	CreateStaffAccount(context.Context, int64, string, string, string, string) (domain.StaffAccountSummary, error)
	ListStudentsForStaff(context.Context, int64) ([]domain.AdminStudent, error)
	AssignStudentCurator(context.Context, int64, int64, int64) error
	EndStudentCuratorAssignment(context.Context, int64, int64) error
	SetStaffAccountStatus(context.Context, int64, int64, string) error
	ResetStaffPassword(context.Context, int64, int64, string) error
	ResetStaffMFA(context.Context, int64, int64, [32]byte, int64, string, string) error
}

// StaffManagementService содержит операции управления сотрудниками и назначениями.
// Проверка ролей повторяется в репозитории и HTTP middleware: UI не является границей безопасности.
type StaffMFAResetReauthenticator interface {
	ReauthenticateForAdminMFASensitiveAction(context.Context, int64, [32]byte, string, string) (int64, error)
}

type StaffManagementService struct {
	store              StaffManagementStore
	events             ConversationEventPublisher
	mfaReauthenticator StaffMFAResetReauthenticator
}

func NewStaffManagementService(store StaffManagementStore, eventPublishers ...ConversationEventPublisher) *StaffManagementService {
	service := &StaffManagementService{store: store}
	if len(eventPublishers) > 0 {
		service.events = eventPublishers[0]
	}
	return service
}

// NewStaffManagementServiceWithMFAReauth configures the password/TOTP verifier
// required for administrative MFA resets. Without it, the operation fails closed.
func NewStaffManagementServiceWithMFAReauth(
	store StaffManagementStore,
	reauthenticator StaffMFAResetReauthenticator,
	eventPublishers ...ConversationEventPublisher,
) *StaffManagementService {
	service := NewStaffManagementService(store, eventPublishers...)
	service.mfaReauthenticator = reauthenticator
	return service
}

func (s *StaffManagementService) ListStaffAccounts(ctx context.Context, actorID int64) ([]domain.StaffAccountSummary, error) {
	if actorID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListStaffAccounts(ctx, actorID)
}

func (s *StaffManagementService) CreateStaffAccount(ctx context.Context, actorID int64, displayName, email, roleCode string) (domain.CreatedStaffAccount, error) {
	displayName = strings.TrimSpace(displayName)
	email = strings.ToLower(strings.TrimSpace(email))
	roleCode = strings.TrimSpace(roleCode)
	if actorID <= 0 || displayName == "" || len(displayName) > 200 ||
		!validStaffEmail(email) || (roleCode != "administrator" && roleCode != "curator") {
		return domain.CreatedStaffAccount{}, domain.ErrInvalidInput
	}

	temporaryPassword, err := newTemporaryStaffPassword()
	if err != nil {
		return domain.CreatedStaffAccount{}, err
	}
	passwordHash, err := auth.HashPassword(temporaryPassword)
	if err != nil {
		return domain.CreatedStaffAccount{}, err
	}
	account, err := s.store.CreateStaffAccount(ctx, actorID, displayName, email, passwordHash, roleCode)
	if err != nil {
		return domain.CreatedStaffAccount{}, err
	}
	return domain.CreatedStaffAccount{Account: account, TemporaryPassword: temporaryPassword}, nil
}

func (s *StaffManagementService) ListStudents(ctx context.Context, actorID int64) ([]domain.AdminStudent, error) {
	if actorID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	return s.store.ListStudentsForStaff(ctx, actorID)
}

// SetStudentLabel changes only the internal staff-facing name. An empty label clears the override.
func (s *StaffManagementService) SetStudentLabel(ctx context.Context, actorID, studentID int64, label string) error {
	label = strings.TrimSpace(label)
	if actorID <= 0 || studentID <= 0 || !utf8.ValidString(label) ||
		utf8.RuneCountInString(label) > 120 || strings.ContainsAny(label, "\r\n\t") {
		return domain.ErrInvalidInput
	}
	updater, ok := s.store.(interface {
		SetStudentLabel(context.Context, int64, int64, string) error
	})
	if !ok {
		return domain.ErrInvalidState
	}
	return updater.SetStudentLabel(ctx, actorID, studentID, label)
}

func (s *StaffManagementService) AssignCurator(ctx context.Context, actorID, studentID, curatorStaffID int64) error {
	if actorID <= 0 || studentID <= 0 || curatorStaffID <= 0 {
		return domain.ErrInvalidInput
	}
	if err := s.store.AssignStudentCurator(ctx, actorID, studentID, curatorStaffID); err != nil {
		return err
	}
	if s.events != nil {
		s.events.PublishConversationChanged()
	}
	return nil
}

func (s *StaffManagementService) SetAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if actorID <= 0 || targetID <= 0 || actorID == targetID || (status != "active" && status != "inactive") {
		return domain.ErrInvalidInput
	}
	return s.store.SetStaffAccountStatus(ctx, actorID, targetID, status)
}

// ResetPassword creates a new one-time credential. The store persists only its password hash.
func (s *StaffManagementService) ResetPassword(ctx context.Context, actorID, targetID int64) (string, error) {
	if actorID <= 0 || targetID <= 0 || actorID == targetID {
		return "", domain.ErrInvalidInput
	}
	temporaryPassword, err := newTemporaryStaffPassword()
	if err != nil {
		return "", err
	}
	passwordHash, err := auth.HashPassword(temporaryPassword)
	if err != nil {
		return "", err
	}
	if err := s.store.ResetStaffPassword(ctx, actorID, targetID, passwordHash); err != nil {
		return "", err
	}
	return temporaryPassword, nil
}

// ResetStaffMFA requires target-email confirmation and an operator reason for the audit trail.
func (s *StaffManagementService) ResetStaffMFA(
	ctx context.Context,
	actorID, targetID int64,
	actorSessionHash [32]byte,
	currentPassword, currentTOTP, confirmationEmail, reason string,
) error {
	confirmationEmail = strings.ToLower(strings.TrimSpace(confirmationEmail))
	currentTOTP = strings.TrimSpace(currentTOTP)
	reason = strings.TrimSpace(reason)
	var zeroHash [32]byte
	if actorID <= 0 || targetID <= 0 || actorID == targetID ||
		actorSessionHash == zeroHash || currentPassword == "" || len(currentPassword) > 1024 ||
		len(currentTOTP) != 6 || !validStaffEmail(confirmationEmail) ||
		utf8.RuneCountInString(reason) < 10 || utf8.RuneCountInString(reason) > 500 ||
		!utf8.ValidString(reason) || strings.ContainsAny(reason, "\r\n\t") {
		return domain.ErrInvalidInput
	}
	if s.mfaReauthenticator == nil {
		return domain.ErrInvalidState
	}
	authVersion, err := s.mfaReauthenticator.ReauthenticateForAdminMFASensitiveAction(
		ctx, actorID, actorSessionHash, currentPassword, currentTOTP,
	)
	if err != nil {
		return err
	}
	return s.store.ResetStaffMFA(ctx, actorID, targetID, actorSessionHash, authVersion, confirmationEmail, reason)
}

func (s *StaffManagementService) EndCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if actorID <= 0 || studentID <= 0 {
		return domain.ErrInvalidInput
	}
	if err := s.store.EndStudentCuratorAssignment(ctx, actorID, studentID); err != nil {
		return err
	}
	if s.events != nil {
		s.events.PublishConversationChanged()
	}
	return nil
}

func validStaffEmail(value string) bool {
	if value == "" || len(value) > 254 || strings.ContainsAny(value, "\r\n") {
		return false
	}
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value
}

func newTemporaryStaffPassword() (string, error) {
	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(randomBytes), nil
}
