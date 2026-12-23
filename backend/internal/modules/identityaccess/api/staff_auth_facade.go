package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

func NewStaffAuthenticationFacade(useCases *application.StaffAuthenticationService) StaffAuthentication {
	return &staffAuthenticationFacade{useCases: useCases}
}

type staffAuthenticationFacade struct {
	useCases *application.StaffAuthenticationService
}

var _ StaffAuthentication = (*staffAuthenticationFacade)(nil)

func (f *staffAuthenticationFacade) Login(ctx context.Context, command StaffLoginCommand) (StaffLoginResult, error) {
	if f == nil || f.useCases == nil {
		return StaffLoginResult{}, domain.ErrInvalidState
	}
	grant, err := f.useCases.Login(
		ctx, command.Email, command.Password, command.TrustedDeviceToken,
		command.UserAgent, command.IPAddress,
	)
	if err != nil {
		return StaffLoginResult{}, err
	}
	return mapStaffLoginGrant(grant), nil
}

func (f *staffAuthenticationFacade) VerifyMFA(ctx context.Context, command StaffMFAVerifyCommand) (StaffLoginResult, error) {
	if f == nil || f.useCases == nil {
		return StaffLoginResult{}, domain.ErrInvalidState
	}
	grant, err := f.useCases.VerifyMFA(
		ctx, command.ChallengeToken, command.Code, command.UserAgent, command.IPAddress,
	)
	if err != nil {
		return StaffLoginResult{}, err
	}
	return mapStaffLoginGrant(grant), nil
}

func (f *staffAuthenticationFacade) MFAChallengeEmail(ctx context.Context, token string) (string, error) {
	if f == nil || f.useCases == nil {
		return "", domain.ErrInvalidState
	}
	return f.useCases.MFAChallengeEmail(ctx, token)
}

func (f *staffAuthenticationFacade) AuthenticateSession(ctx context.Context, token string) (AuthenticatedStaffSession, error) {
	if f == nil || f.useCases == nil {
		return AuthenticatedStaffSession{}, domain.ErrInvalidState
	}
	state, err := f.useCases.AuthenticateSession(ctx, token)
	if err != nil {
		return AuthenticatedStaffSession{}, err
	}
	return AuthenticatedStaffSession{
		Staff: mapStaffPrincipal(state.Principal), ExpiresAt: state.ExpiresAt,
		LastSeenAt: state.LastSeenAt, MFAAuthenticated: state.Principal.MFAAuthenticated,
	}, nil
}

func (f *staffAuthenticationFacade) ValidateCSRFToken(ctx context.Context, sessionToken, csrfToken string) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.ValidateCSRFToken(ctx, sessionToken, csrfToken)
}

func (f *staffAuthenticationFacade) TouchSession(ctx context.Context, token string) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.TouchSession(ctx, token)
}

func (f *staffAuthenticationFacade) Logout(ctx context.Context, token string) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.Logout(ctx, token)
}

func (f *staffAuthenticationFacade) ChangePassword(ctx context.Context, command StaffChangePasswordCommand) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.ChangePassword(
		ctx, domain.StaffID(command.StaffID), command.CurrentPassword, command.NewPassword,
	)
}

func (f *staffAuthenticationFacade) ListSessions(ctx context.Context, staffID int64, currentToken string) ([]StaffSessionInfo, error) {
	if f == nil || f.useCases == nil {
		return nil, domain.ErrInvalidState
	}
	sessions, err := f.useCases.ListSessions(ctx, domain.StaffID(staffID), currentToken)
	if err != nil {
		return nil, err
	}
	result := make([]StaffSessionInfo, 0, len(sessions))
	for _, session := range sessions {
		result = append(result, StaffSessionInfo{
			ID: session.ID, UserAgent: session.UserAgent, IPAddress: session.IPAddress,
			CreatedAt: session.CreatedAt, LastSeenAt: session.LastSeenAt,
			ExpiresAt: session.ExpiresAt, IsCurrent: session.IsCurrent,
		})
	}
	return result, nil
}

func (f *staffAuthenticationFacade) RevokeSession(
	ctx context.Context,
	staffID, sessionID int64,
	currentToken string,
) (bool, error) {
	if f == nil || f.useCases == nil {
		return false, domain.ErrInvalidState
	}
	return f.useCases.RevokeSession(ctx, domain.StaffID(staffID), sessionID, currentToken)
}

func (f *staffAuthenticationFacade) RevokeOtherSessions(
	ctx context.Context,
	staffID int64,
	currentToken string,
) (int64, error) {
	if f == nil || f.useCases == nil {
		return 0, domain.ErrInvalidState
	}
	return f.useCases.RevokeOtherSessions(ctx, domain.StaffID(staffID), currentToken)
}

func mapStaffLoginGrant(grant application.StaffLoginGrant) StaffLoginResult {
	return StaffLoginResult{
		MFARequired: grant.MFARequired, MFAEnrollment: grant.MFAEnrollment,
		MFAChallengeToken: grant.MFAChallengeToken, TOTPSecret: grant.TOTPSecret,
		TOTPUri: grant.TOTPUri, RecoveryCodes: append([]string(nil), grant.RecoveryCodes...),
		Staff: mapStaffPrincipal(grant.Principal), SessionToken: grant.SessionToken,
		CSRFToken: grant.CSRFToken, ExpiresAt: grant.ExpiresAt,
		TrustedDeviceToken:     grant.TrustedDeviceToken,
		TrustedDeviceExpiresAt: grant.TrustedDeviceExpiresAt,
	}
}

func mapStaffPrincipal(principal domain.StaffPrincipal) StaffIdentity {
	roles := make([]string, 0, len(principal.Roles))
	for _, role := range principal.Roles {
		roles = append(roles, string(role))
	}
	return StaffIdentity{
		ID: int64(principal.ID), DisplayName: principal.DisplayName,
		Email: principal.Email, Roles: roles,
		MustChangePassword: principal.MustChangePassword,
	}
}
