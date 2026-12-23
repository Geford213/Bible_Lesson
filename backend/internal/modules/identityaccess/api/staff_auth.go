// Package api is the only supported integration surface of the Identity &
// Access module. Its contracts intentionally use transport-neutral DTOs and
// primitive identifiers rather than exposing internal Domain or adapter types.
package api

import (
	"context"
	"time"
)

type StaffIdentity struct {
	ID                 int64
	DisplayName        string
	Email              string
	Roles              []string
	MustChangePassword bool
}

type AuthenticatedStaffSession struct {
	Staff            StaffIdentity
	ExpiresAt        time.Time
	LastSeenAt       time.Time
	MFAAuthenticated bool
}

type StaffSessionInfo struct {
	ID         int64
	UserAgent  string
	IPAddress  string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	IsCurrent  bool
}

type StaffLoginCommand struct {
	Email              string
	Password           string
	TrustedDeviceToken string
	UserAgent          string
	IPAddress          string
}

// StaffLoginResult may contain one-time secrets required by the HTTP adapter
// to set secure cookies or complete MFA enrollment. Never serialize the whole
// value into a response body or write it to logs.
type StaffLoginResult struct {
	MFARequired            bool
	MFAEnrollment          bool
	MFAChallengeToken      string
	TOTPSecret             string
	TOTPUri                string
	RecoveryCodes          []string
	Staff                  StaffIdentity
	SessionToken           string
	CSRFToken              string
	ExpiresAt              time.Time
	TrustedDeviceToken     string
	TrustedDeviceExpiresAt time.Time
}

type StaffMFAVerifyCommand struct {
	ChallengeToken string
	Code           string
	UserAgent      string
	IPAddress      string
}

type StaffChangePasswordCommand struct {
	StaffID         int64
	CurrentPassword string
	NewPassword     string
}

type StaffAuthentication interface {
	// Login still requires the account password when a trusted-device token is supplied.
	Login(context.Context, StaffLoginCommand) (StaffLoginResult, error)
	VerifyMFA(context.Context, StaffMFAVerifyCommand) (StaffLoginResult, error)
	// MFAChallengeEmail is a read-only lookup used only to key account-level login throttles.
	MFAChallengeEmail(context.Context, string) (string, error)
	AuthenticateSession(context.Context, string) (AuthenticatedStaffSession, error)
	// ValidateCSRFToken checks the supplied CSRF token against the digest bound
	// to the authenticated session; the digest itself is not exposed to callers.
	ValidateCSRFToken(context.Context, string, string) error
	TouchSession(context.Context, string) error
	Logout(context.Context, string) error
	ChangePassword(context.Context, StaffChangePasswordCommand) error
	ListSessions(context.Context, int64, string) ([]StaffSessionInfo, error)
	RevokeSession(context.Context, int64, int64, string) (bool, error)
	RevokeOtherSessions(context.Context, int64, string) (int64, error)
}
