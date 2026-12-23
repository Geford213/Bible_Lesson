package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

type staffLoginResult struct {
	MFARequired            bool
	MFAEnrollment          bool
	MFAChallengeToken      string
	TOTPSecret             string
	TOTPUri                string
	RecoveryCodes          []string
	StaffID                int64
	DisplayName            string
	Email                  string
	Roles                  []string
	MustChangePassword     bool
	SessionToken           string
	CSRFToken              string
	ExpiresAt              time.Time
	TrustedDeviceToken     string
	TrustedDeviceExpiresAt time.Time
}

type staffMFADeviceRotationStart struct {
	RotationID int64
	TOTPSecret string
	TOTPUri    string
	ExpiresAt  time.Time
}

var (
	errInvalidStaffCredentials    = errors.New("invalid staff credentials")
	errInvalidStaffSession        = errors.New("invalid staff session")
	errInvalidMFACode             = errors.New("invalid or expired staff MFA challenge")
	errInvalidMFAReauthentication = errors.New("invalid staff MFA reauthentication")
)

func isStaffMFARecoveryCode(code string) bool {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(normalized) != 16 {
		return false
	}
	for _, r := range normalized {
		if !((r >= 'A' && r <= 'Z') || (r >= '2' && r <= '7')) {
			return false
		}
	}
	return true
}

type identityAccessStaffAdapter struct {
	authentication identityapi.StaffAuthentication
	passwords      identityapi.StaffPasswordChange
	mfa            identityapi.StaffMFAAdministration
}

var (
	_ StaffAuthAPI                   = (*identityAccessStaffAdapter)(nil)
	_ staffTrustedDeviceAuthAPI      = (*identityAccessStaffAdapter)(nil)
	_ StaffMFAAuthAPI                = (*identityAccessStaffAdapter)(nil)
	_ staffSessionManagementAPI      = (*identityAccessStaffAdapter)(nil)
	_ staffMFATokenSelfManagementAPI = (*identityAccessStaffAdapter)(nil)
	_ staffPasswordAPI               = (*identityAccessStaffAdapter)(nil)
	_ staffSessionTouchWithIdentity  = (*identityAccessStaffAdapter)(nil)
	_ staffSessionCSRFTokenValidator = (*identityAccessStaffAdapter)(nil)
)

// NewIdentityAccessStaffAdapter switches staff HTTP authentication, sessions,
// password changes and MFA self-service to the Identity & Access module.
func NewIdentityAccessStaffAdapter(
	authentication identityapi.StaffAuthentication,
	passwords identityapi.StaffPasswordChange,
	mfa identityapi.StaffMFAAdministration,
) StaffAuthAPI {
	return &identityAccessStaffAdapter{authentication: authentication, passwords: passwords, mfa: mfa}
}

func (a *identityAccessStaffAdapter) Login(ctx context.Context, email, password string) (staffLoginResult, error) {
	return a.LoginWithTrustedDevice(ctx, email, password, "", "", "")
}

func (a *identityAccessStaffAdapter) LoginWithTrustedDevice(
	ctx context.Context,
	email, password, trustedDeviceToken, userAgent, ipAddress string,
) (staffLoginResult, error) {
	if a == nil || a.authentication == nil {
		return staffLoginResult{}, domain.ErrInvalidState
	}
	grant, err := a.authentication.Login(ctx, identityapi.StaffLoginCommand{
		Email: email, Password: password, TrustedDeviceToken: trustedDeviceToken,
		UserAgent: userAgent, IPAddress: ipAddress,
	})
	if err != nil {
		return staffLoginResult{}, mapIdentityAccessError(err)
	}
	return mapIdentityAccessLoginResult(grant), nil
}

func (a *identityAccessStaffAdapter) VerifyMFA(ctx context.Context, challengeToken, code string) (staffLoginResult, error) {
	return a.VerifyMFAWithDevice(ctx, challengeToken, code, "", "")
}

func (a *identityAccessStaffAdapter) VerifyMFAWithDevice(
	ctx context.Context,
	challengeToken, code, userAgent, ipAddress string,
) (staffLoginResult, error) {
	if a == nil || a.authentication == nil {
		return staffLoginResult{}, domain.ErrInvalidState
	}
	grant, err := a.authentication.VerifyMFA(ctx, identityapi.StaffMFAVerifyCommand{
		ChallengeToken: challengeToken, Code: code, UserAgent: userAgent, IPAddress: ipAddress,
	})
	if err != nil {
		return staffLoginResult{}, mapIdentityAccessError(err)
	}
	return mapIdentityAccessLoginResult(grant), nil
}

func (a *identityAccessStaffAdapter) MFAChallengeEmail(ctx context.Context, token string) (string, error) {
	if a == nil || a.authentication == nil {
		return "", domain.ErrInvalidState
	}
	email, err := a.authentication.MFAChallengeEmail(ctx, token)
	if err != nil {
		return "", mapIdentityAccessError(err)
	}
	return email, nil
}

func (a *identityAccessStaffAdapter) AuthenticateSession(ctx context.Context, token string) (domain.StaffSessionIdentity, error) {
	if a == nil || a.authentication == nil {
		return domain.StaffSessionIdentity{}, domain.ErrInvalidState
	}
	session, err := a.authentication.AuthenticateSession(ctx, token)
	if err != nil {
		return domain.StaffSessionIdentity{}, mapIdentityAccessError(err)
	}
	return domain.StaffSessionIdentity{
		StaffID: int64(session.Staff.ID), DisplayName: session.Staff.DisplayName,
		Email: session.Staff.Email, Roles: append([]string(nil), session.Staff.Roles...),
		ExpiresAt: session.ExpiresAt, LastSeenAt: session.LastSeenAt,
		MustChangePassword: session.Staff.MustChangePassword, MFAAuthenticated: session.MFAAuthenticated,
	}, nil
}

func (a *identityAccessStaffAdapter) Logout(ctx context.Context, token string) error {
	if a == nil || a.authentication == nil {
		return domain.ErrInvalidState
	}
	return mapIdentityAccessError(a.authentication.Logout(ctx, token))
}

func (a *identityAccessStaffAdapter) ValidateCSRFToken(ctx context.Context, sessionToken, csrfToken string) error {
	if a == nil || a.authentication == nil {
		return domain.ErrInvalidState
	}
	return mapIdentityAccessError(a.authentication.ValidateCSRFToken(ctx, sessionToken, csrfToken))
}

func (a *identityAccessStaffAdapter) TouchSession(ctx context.Context, token string, _ domain.StaffSessionIdentity) error {
	if a == nil || a.authentication == nil {
		return domain.ErrInvalidState
	}
	return mapIdentityAccessError(a.authentication.TouchSession(ctx, token))
}

func (a *identityAccessStaffAdapter) ListSessions(
	ctx context.Context, identity domain.StaffSessionIdentity, currentToken string,
) ([]domain.StaffSessionInfo, error) {
	if a == nil || a.authentication == nil {
		return nil, domain.ErrInvalidState
	}
	sessions, err := a.authentication.ListSessions(ctx, identity.StaffID, currentToken)
	if err != nil {
		return nil, mapIdentityAccessError(err)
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

func (a *identityAccessStaffAdapter) RevokeSession(
	ctx context.Context, staffID, sessionID int64, currentToken string,
) (bool, error) {
	if a == nil || a.authentication == nil {
		return false, domain.ErrInvalidState
	}
	wasCurrent, err := a.authentication.RevokeSession(ctx, staffID, sessionID, currentToken)
	if err != nil {
		return false, mapIdentityAccessError(err)
	}
	return wasCurrent, nil
}

func (a *identityAccessStaffAdapter) RevokeOtherSessions(
	ctx context.Context, staffID int64, currentToken string,
) (int64, error) {
	if a == nil || a.authentication == nil {
		return 0, domain.ErrInvalidState
	}
	count, err := a.authentication.RevokeOtherSessions(ctx, staffID, currentToken)
	if err != nil {
		return 0, mapIdentityAccessError(err)
	}
	return count, nil
}

func (a *identityAccessStaffAdapter) ChangePassword(
	ctx context.Context, staffID int64, currentPassword, newPassword string,
) error {
	if a == nil {
		return domain.ErrInvalidState
	}
	if a.passwords != nil {
		return mapIdentityAccessError(a.passwords.ChangePassword(ctx, identityapi.ChangeStaffPasswordCommand{
			StaffID: staffID, CurrentPassword: currentPassword, NewPassword: newPassword,
		}))
	}
	if a.authentication != nil {
		return mapIdentityAccessError(a.authentication.ChangePassword(ctx, identityapi.StaffChangePasswordCommand{
			StaffID: staffID, CurrentPassword: currentPassword, NewPassword: newPassword,
		}))
	}
	return domain.ErrInvalidState
}

func (a *identityAccessStaffAdapter) GetStaffMFAStatus(ctx context.Context, staffID int64) (domain.StaffMFAStatus, error) {
	if a == nil || a.mfa == nil {
		return domain.StaffMFAStatus{}, domain.ErrInvalidState
	}
	status, err := a.mfa.GetStatus(ctx, staffID)
	if err != nil {
		return domain.StaffMFAStatus{}, mapIdentityAccessError(err)
	}
	return domain.StaffMFAStatus{
		Enabled: status.Enabled, DeviceConnected: status.DeviceConnected,
		ConfiguredAt: status.ConfiguredAt, RecoveryCodesRemaining: status.RecoveryCodesRemaining,
		RecoveryCodesLastRotatedAt: status.RecoveryCodesLastRotatedAt,
		DeviceRotationPending:      status.DeviceRotationPending,
		DeviceRotationID:           status.DeviceRotationID,
		DeviceRotationExpiresAt:    status.DeviceRotationExpiresAt,
	}, nil
}

func (a *identityAccessStaffAdapter) StartStaffMFADeviceRotation(
	ctx context.Context, staffID int64, sessionToken, currentPassword, currentTOTP string,
) (staffMFADeviceRotationStart, error) {
	if a == nil || a.mfa == nil {
		return staffMFADeviceRotationStart{}, domain.ErrInvalidState
	}
	rotation, err := a.mfa.StartDeviceRotation(ctx, identityapi.StartStaffMFADeviceRotationCommand{
		StaffID: staffID, SessionToken: sessionToken, CurrentPassword: currentPassword, CurrentTOTP: currentTOTP,
	})
	if err != nil {
		return staffMFADeviceRotationStart{}, mapIdentityAccessReauthenticationError(err)
	}
	return staffMFADeviceRotationStart{
		RotationID: rotation.RotationID, TOTPSecret: rotation.TOTPSecret,
		TOTPUri: rotation.TOTPUri, ExpiresAt: rotation.ExpiresAt,
	}, nil
}

func (a *identityAccessStaffAdapter) CompleteStaffMFADeviceRotation(
	ctx context.Context, staffID, rotationID int64, sessionToken, newTOTP string,
) ([]string, error) {
	if a == nil || a.mfa == nil {
		return nil, domain.ErrInvalidState
	}
	codes, err := a.mfa.CompleteDeviceRotation(ctx, identityapi.CompleteStaffMFADeviceRotationCommand{
		StaffID: staffID, RotationID: rotationID, SessionToken: sessionToken, NewTOTP: newTOTP,
	})
	if err != nil {
		return nil, mapIdentityAccessError(err)
	}
	return codes, nil
}

func (a *identityAccessStaffAdapter) CancelStaffMFADeviceRotation(
	ctx context.Context, staffID, rotationID int64, sessionToken string,
) error {
	if a == nil || a.mfa == nil {
		return domain.ErrInvalidState
	}
	return mapIdentityAccessError(a.mfa.CancelDeviceRotation(ctx, identityapi.CancelStaffMFADeviceRotationCommand{
		StaffID: staffID, RotationID: rotationID, SessionToken: sessionToken,
	}))
}

func (a *identityAccessStaffAdapter) RotateStaffMFARecoveryCodes(
	ctx context.Context, staffID int64, sessionToken, currentPassword, currentTOTP string,
) ([]string, error) {
	if a == nil || a.mfa == nil {
		return nil, domain.ErrInvalidState
	}
	codes, err := a.mfa.RotateRecoveryCodes(ctx, identityapi.RotateStaffMFARecoveryCodesCommand{
		StaffID: staffID, SessionToken: sessionToken,
		CurrentPassword: currentPassword, CurrentTOTP: currentTOTP,
	})
	if err != nil {
		return nil, mapIdentityAccessReauthenticationError(err)
	}
	return codes, nil
}

func mapIdentityAccessLoginResult(grant identityapi.StaffLoginResult) staffLoginResult {
	return staffLoginResult{
		MFARequired: grant.MFARequired, MFAEnrollment: grant.MFAEnrollment,
		MFAChallengeToken: grant.MFAChallengeToken, TOTPSecret: grant.TOTPSecret,
		TOTPUri: grant.TOTPUri, RecoveryCodes: append([]string(nil), grant.RecoveryCodes...),
		StaffID: int64(grant.Staff.ID), DisplayName: grant.Staff.DisplayName,
		Email: grant.Staff.Email, Roles: append([]string(nil), grant.Staff.Roles...),
		MustChangePassword: grant.Staff.MustChangePassword,
		SessionToken:       grant.SessionToken, CSRFToken: grant.CSRFToken,
		ExpiresAt: grant.ExpiresAt, TrustedDeviceToken: grant.TrustedDeviceToken,
		TrustedDeviceExpiresAt: grant.TrustedDeviceExpiresAt,
	}
}

func mapIdentityAccessError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, identityapi.ErrInvalidCredentials), errors.Is(err, identityapi.ErrUnauthenticated):
		return errInvalidStaffCredentials
	case errors.Is(err, identityapi.ErrInvalidSession), errors.Is(err, identityapi.ErrInvalidMiniAppSession):
		return errInvalidStaffSession
	case errors.Is(err, identityapi.ErrInvalidMFACode):
		return errInvalidMFACode
	case errors.Is(err, identityapi.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, identityapi.ErrConflict):
		return domain.ErrConflict
	case errors.Is(err, identityapi.ErrInvalidInput):
		return domain.ErrInvalidInput
	case errors.Is(err, identityapi.ErrRateLimited):
		return domain.ErrRateLimited
	case errors.Is(err, identityapi.ErrInvalidState):
		return domain.ErrInvalidState
	default:
		return err
	}
}

func mapIdentityAccessReauthenticationError(err error) error {
	if errors.Is(err, identityapi.ErrInvalidCredentials) || errors.Is(err, identityapi.ErrInvalidMFACode) {
		return errInvalidMFAReauthentication
	}
	return mapIdentityAccessError(err)
}

// staffStudentManagementAPI is the legacy application boundary retained for
// student assignment and staff-facing labels. Identity operations never fall
// back to the legacy StaffManagementService.
type staffStudentManagementAPI interface {
	ListStudents(context.Context, int64) ([]domain.AdminStudent, error)
	AssignCurator(context.Context, int64, int64, int64) error
	EndCuratorAssignment(context.Context, int64, int64) error
	SetStudentLabel(context.Context, int64, int64, string) error
}

type identityAccessStaffManagementAdapter struct {
	staffStudentManagementAPI
	accounts identityapi.StaffAccountAdministration
	mfa      identityapi.StaffMFAAdministration
}

var _ StaffManagementAPI = (*identityAccessStaffManagementAdapter)(nil)

func NewIdentityAccessStaffManagementAdapter(
	students staffStudentManagementAPI,
	accounts identityapi.StaffAccountAdministration,
	mfa identityapi.StaffMFAAdministration,
) StaffManagementAPI {
	return &identityAccessStaffManagementAdapter{staffStudentManagementAPI: students, accounts: accounts, mfa: mfa}
}

func (a *identityAccessStaffManagementAdapter) ListStaffAccounts(
	ctx context.Context, actorID int64,
) ([]domain.StaffAccountSummary, error) {
	if a == nil || a.accounts == nil {
		return nil, domain.ErrInvalidState
	}
	accounts, err := a.accounts.ListStaffAccounts(ctx, actorID)
	if err != nil {
		return nil, mapIdentityAccessError(err)
	}
	result := make([]domain.StaffAccountSummary, 0, len(accounts))
	for _, account := range accounts {
		result = append(result, mapIdentityAccessStaffAccount(account))
	}
	return result, nil
}

func (a *identityAccessStaffManagementAdapter) CreateStaffAccount(
	ctx context.Context, actorID int64, displayName, email, role string,
) (domain.CreatedStaffAccount, error) {
	if a == nil || a.accounts == nil {
		return domain.CreatedStaffAccount{}, domain.ErrInvalidState
	}
	created, err := a.accounts.CreateStaffAccount(ctx, identityapi.CreateStaffAccountCommand{
		ActorID: actorID, DisplayName: displayName, Email: email, InitialRole: role,
	})
	if err != nil {
		return domain.CreatedStaffAccount{}, mapIdentityAccessError(err)
	}
	return domain.CreatedStaffAccount{
		Account: mapIdentityAccessStaffAccount(created.Account), TemporaryPassword: created.TemporaryPassword,
	}, nil
}

func (a *identityAccessStaffManagementAdapter) SetAccountStatus(
	ctx context.Context, actorID, targetID int64, status string,
) error {
	if a == nil || a.accounts == nil {
		return domain.ErrInvalidState
	}
	return mapIdentityAccessError(a.accounts.SetAccountStatus(ctx, actorID, targetID, status))
}

func (a *identityAccessStaffManagementAdapter) SetStudentLabel(
	ctx context.Context, actorID, studentID int64, label string,
) error {
	if a == nil || a.staffStudentManagementAPI == nil {
		return domain.ErrInvalidState
	}
	return a.staffStudentManagementAPI.SetStudentLabel(ctx, actorID, studentID, label)
}

func (a *identityAccessStaffManagementAdapter) ResetPassword(
	ctx context.Context, actorID, targetID int64,
) (string, error) {
	if a == nil || a.accounts == nil {
		return "", domain.ErrInvalidState
	}
	password, err := a.accounts.ResetPassword(ctx, actorID, targetID)
	if err != nil {
		return "", mapIdentityAccessError(err)
	}
	return password, nil
}

func (a *identityAccessStaffManagementAdapter) ResetStaffMFAWithToken(
	ctx context.Context, actorID, targetID int64, sessionToken, currentPassword, currentTOTP, confirmationEmail, reason string,
) error {
	if a == nil || a.mfa == nil {
		return domain.ErrInvalidState
	}
	return mapIdentityAccessReauthenticationError(a.mfa.ResetStaffMFA(ctx, identityapi.ResetStaffMFACommand{
		ActorID: actorID, TargetID: targetID, SessionToken: sessionToken,
		CurrentPassword: currentPassword, CurrentTOTP: currentTOTP,
		ConfirmationEmail: confirmationEmail, Reason: reason,
	}))
}

func mapIdentityAccessStaffAccount(account identityapi.StaffAccount) domain.StaffAccountSummary {
	return domain.StaffAccountSummary{
		ID: account.ID, DisplayName: account.DisplayName, Email: account.Email,
		AccountStatus: account.AccountStatus, Roles: append([]string(nil), account.Roles...),
		MustChangePassword: account.MustChangePassword, MFAEnabled: account.MFAEnabled,
		MFALastResetAt:            account.MFALastResetAt,
		MFALastResetByDisplayName: account.MFALastResetByDisplayName, CreatedAt: account.CreatedAt,
	}
}

type identityAccessStaffAuthoringAdapter struct {
	StaffAuthoringAPI
	roles identityapi.StaffRoleAdministration
}

func NewIdentityAccessStaffAuthoringAdapter(
	legacy StaffAuthoringAPI,
	roles identityapi.StaffRoleAdministration,
) StaffAuthoringAPI {
	return &identityAccessStaffAuthoringAdapter{StaffAuthoringAPI: legacy, roles: roles}
}

func (a *identityAccessStaffAuthoringAdapter) AssignStaffRole(
	ctx context.Context, actorID, targetID int64, role string,
) error {
	if a == nil || a.roles == nil {
		return domain.ErrInvalidState
	}
	return mapIdentityAccessError(a.roles.AssignStaffRole(ctx, actorID, targetID, role))
}

func (a *identityAccessStaffAuthoringAdapter) RevokeStaffRole(
	ctx context.Context, actorID, targetID int64, role string,
) error {
	if a == nil || a.roles == nil {
		return domain.ErrInvalidState
	}
	return mapIdentityAccessError(a.roles.RevokeStaffRole(ctx, actorID, targetID, role))
}

type identityAccessMiniAppStudents struct {
	identity    identityapi.StudentIdentityService
	assignments MiniAppStudentRegistrar
}

var (
	_ MiniAppStudentRegistrar = (*identityAccessMiniAppStudents)(nil)
	_ MiniAppStudentReader    = (*identityAccessMiniAppStudents)(nil)
	_ MiniAppPersonalDataAPI  = (*identityAccessMiniAppStudents)(nil)
	_ studentLabelUpdater     = (*identityAccessStaffManagementAdapter)(nil)
)

func NewIdentityAccessMiniAppStudents(
	identity identityapi.StudentIdentityService,
	assignments MiniAppStudentRegistrar,
) MiniAppStudentRegistrar {
	return &identityAccessMiniAppStudents{identity: identity, assignments: assignments}
}

func (a *identityAccessMiniAppStudents) EnsureByTelegramID(
	ctx context.Context, params domain.EnsureStudentParams,
) (domain.Student, error) {
	if a == nil || a.identity == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := a.identity.EnsureByTelegramID(ctx, identityapi.EnsureStudentCommand{
		TelegramID: params.TelegramID, DisplayName: params.DisplayName,
		TelegramUsername: params.TelegramUsername, PreferredName: params.PreferredName,
	})
	if err != nil {
		return domain.Student{}, mapIdentityAccessStudentError(err)
	}
	return mapIdentityAccessStudent(student), nil
}

func (a *identityAccessMiniAppStudents) GetByTelegramID(ctx context.Context, telegramID int64) (domain.Student, error) {
	if a == nil || a.identity == nil {
		return domain.Student{}, domain.ErrInvalidState
	}
	student, err := a.identity.GetByTelegramID(ctx, telegramID)
	if err != nil {
		return domain.Student{}, mapIdentityAccessStudentError(err)
	}
	return mapIdentityAccessStudent(student), nil
}

func (a *identityAccessMiniAppStudents) EnsureCuratorAssigned(ctx context.Context, studentID int64) error {
	if a == nil || a.assignments == nil {
		return domain.ErrInvalidState
	}
	return a.assignments.EnsureCuratorAssigned(ctx, studentID)
}

func (a *identityAccessMiniAppStudents) ExportPersonalData(
	ctx context.Context, studentID int64,
) (json.RawMessage, error) {
	if a == nil || a.assignments == nil {
		return nil, domain.ErrInvalidState
	}
	privacy, ok := a.assignments.(MiniAppPersonalDataAPI)
	if !ok {
		return nil, domain.ErrInvalidState
	}
	return privacy.ExportPersonalData(ctx, studentID)
}

func (a *identityAccessMiniAppStudents) DeletePersonalData(ctx context.Context, studentID int64) error {
	if a == nil || a.assignments == nil {
		return domain.ErrInvalidState
	}
	privacy, ok := a.assignments.(MiniAppPersonalDataAPI)
	if !ok {
		return domain.ErrInvalidState
	}
	return privacy.DeletePersonalData(ctx, studentID)
}

func mapIdentityAccessStudent(student identityapi.StudentIdentity) domain.Student {
	return domain.Student{
		ID: student.ID, TelegramID: student.TelegramID, DisplayName: student.DisplayName,
		TelegramUsername: student.TelegramUsername, PreferredName: student.PreferredName,
		AccountStatus: student.AccountStatus, RegisteredAt: student.RegisteredAt,
		LastActiveAt: student.LastActiveAt, UpdatedAt: student.UpdatedAt,
	}
}

func mapIdentityAccessStudentError(err error) error {
	switch {
	case errors.Is(err, identityapi.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, identityapi.ErrConflict):
		return domain.ErrConflict
	case errors.Is(err, identityapi.ErrInvalidInput):
		return domain.ErrInvalidInput
	case errors.Is(err, identityapi.ErrInvalidState):
		return domain.ErrInvalidState
	default:
		return err
	}
}

type identityAccessMiniAppSessionStore struct {
	sessions identityapi.StudentSessionService
}

var (
	_ MiniAppSessionStore       = (*identityAccessMiniAppSessionStore)(nil)
	_ MiniAppSessionBulkRevoker = (*identityAccessMiniAppSessionStore)(nil)
)

func NewIdentityAccessMiniAppSessionStore(sessions identityapi.StudentSessionService) MiniAppSessionStore {
	return &identityAccessMiniAppSessionStore{sessions: sessions}
}

func (s *identityAccessMiniAppSessionStore) CreateFromInitData(
	ctx context.Context, user telegramWebAppUser, initData string,
) (string, time.Time, error) {
	if s == nil || s.sessions == nil {
		return "", time.Time{}, ErrInvalidMiniAppSession
	}
	grant, err := s.sessions.CreateFromInitData(ctx, initData)
	if err != nil {
		return "", time.Time{}, mapIdentityAccessMiniAppSessionError(err)
	}
	session, err := s.sessions.AuthenticateSession(ctx, grant.Token)
	if err != nil || session.User.ID != user.ID ||
		session.User.FirstName != user.FirstName ||
		session.User.LastName != user.LastName ||
		session.User.Username != user.Username ||
		!grant.ExpiresAt.Equal(session.ExpiresAt) {
		_ = s.sessions.RevokeSession(ctx, grant.Token)
		return "", time.Time{}, ErrInvalidMiniAppSession
	}
	return grant.Token, grant.ExpiresAt, nil
}

func (s *identityAccessMiniAppSessionStore) Authenticate(
	ctx context.Context, token string,
) (MiniAppSessionIdentity, error) {
	if s == nil || s.sessions == nil {
		return MiniAppSessionIdentity{}, ErrInvalidMiniAppSession
	}
	session, err := s.sessions.AuthenticateSession(ctx, token)
	if err != nil {
		return MiniAppSessionIdentity{}, mapIdentityAccessMiniAppSessionError(err)
	}
	return MiniAppSessionIdentity{
		User: telegramWebAppUser{
			ID: session.User.ID, FirstName: session.User.FirstName,
			LastName: session.User.LastName, Username: session.User.Username,
		},
		ExpiresAt: session.ExpiresAt,
	}, nil
}

func (s *identityAccessMiniAppSessionStore) Revoke(ctx context.Context, token string) error {
	if s == nil || s.sessions == nil {
		return ErrInvalidMiniAppSession
	}
	return mapIdentityAccessMiniAppSessionError(s.sessions.RevokeSession(ctx, token))
}

func (s *identityAccessMiniAppSessionStore) RevokeAllForTelegramUser(ctx context.Context, telegramID int64) error {
	if s == nil || s.sessions == nil {
		return ErrInvalidMiniAppSession
	}
	return mapIdentityAccessMiniAppSessionError(s.sessions.RevokeAllForTelegramUser(ctx, telegramID))
}

func mapIdentityAccessMiniAppSessionError(err error) error {
	switch {
	case errors.Is(err, identityapi.ErrInitDataReplay):
		return ErrMiniAppInitDataReplay
	case errors.Is(err, identityapi.ErrInvalidMiniAppSession),
		errors.Is(err, identityapi.ErrInvalidSession),
		errors.Is(err, identityapi.ErrUnauthenticated):
		return ErrInvalidMiniAppSession
	default:
		return err
	}
}
