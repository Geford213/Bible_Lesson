package httpapi

import (
	"context"
	"log/slog"
	"net"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/Quantum103/Tele_arch/auth-service/internal/service"
)

const (
	staffSessionCookieName = "staff_session"
	staffCSRFCookieName    = "staff_csrf"
	staffAuthCookiePath    = "/api/v1/staff/"
	staffCSRFCookiePath    = "/"
	maxStaffLoginBodyBytes = 8 << 10
	maxStaffAdminBodyBytes = 16 << 10
)

// AuthAPI is the application port exposed by Auth Service's HTTP transport.
// The PostgreSQL adapter is deliberately separate and will be connected in the
// database migration stage; HTTP handlers never reach into persistence directly.
type AuthAPI interface {
	Login(context.Context, string, string) (service.StaffLoginResult, error)
	MFAChallengeEmail(context.Context, string) (string, error)
	VerifyMFAWithDevice(context.Context, string, string, string, string) (service.StaffLoginResult, error)
	AuthenticateSession(context.Context, string) (domain.StaffSessionIdentity, error)
	TouchSession(context.Context, string, domain.StaffSessionIdentity) error
	Logout(context.Context, string) error
	ChangePassword(context.Context, int64, string, string) error
	ListSessions(context.Context, domain.StaffSessionIdentity, string) ([]domain.StaffSessionInfo, error)
	RevokeSession(context.Context, int64, int64, string) (bool, error)
	RevokeOtherSessions(context.Context, int64, string) (int64, error)
	GetStaffMFAStatus(context.Context, int64) (domain.StaffMFAStatus, error)
	StartStaffMFADeviceRotation(context.Context, int64, [32]byte, string, string) (service.StaffMFADeviceRotationStart, error)
	CompleteStaffMFADeviceRotation(context.Context, int64, int64, [32]byte, string) ([]string, error)
	CancelStaffMFADeviceRotation(context.Context, int64, int64, [32]byte) error
	RotateStaffMFARecoveryCodes(context.Context, int64, [32]byte, string, string) ([]string, error)
}

// Config contains transport-level security settings. A production deployment
// should supply Redis-backed limiters and a non-empty internal service token.
type Config struct {
	Logger                 *slog.Logger
	CookieSecure           bool
	InternalServiceTokens  map[string]string
	InternalServiceToken   string // deprecated; never used as an authentication fallback
	LoginLimiter           StaffLoginRateLimiter
	SensitiveActionLimiter StaffSensitiveActionRateLimiter
	TrustedProxyCIDRs      []*net.IPNet
	TelegramBotToken       string
	MiniAppSessions        MiniAppSessionStore
	MiniAppRateLimiter     MiniAppRequestRateLimiter
}

type staffSessionContextKey struct{}

type staffLoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type staffMFAVerifyRequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

type staffIdentityResponse struct {
	ID                 int64    `json:"id"`
	DisplayName        string   `json:"display_name"`
	Email              string   `json:"email"`
	Roles                  []string `json:"roles"`
	Permissions             []string `json:"permissions"`
	AuthorizationRevision  int64    `json:"authorization_revision"`
	MustChangePassword     bool     `json:"must_change_password"`
}

type staffLoginResponse struct {
	Staff staffIdentityResponse `json:"staff"`
}

type staffMFAChallengeResponse struct {
	MFARequired    bool   `json:"mfa_required"`
	MFAEnrollment  bool   `json:"mfa_enrollment"`
	ChallengeToken string `json:"challenge_token"`
	TOTPSecret     string `json:"totp_secret,omitempty"`
	TOTPUri        string `json:"totp_uri,omitempty"`
}

type staffMFAVerifyResponse struct {
	Staff         staffIdentityResponse `json:"staff"`
	RecoveryCodes []string               `json:"recovery_codes,omitempty"`
}

type staffMeResponse struct {
	Staff     staffIdentityResponse `json:"staff"`
	ExpiresAt time.Time             `json:"expires_at"`
}

type staffSessionsResponse struct {
	Sessions []domain.StaffSessionInfo `json:"sessions"`
}

type staffRevokeOthersResponse struct {
	RevokedCount int64 `json:"revoked_count"`
}

type changeStaffPasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type staffMFASecurityStatusResponse struct {
	Enabled                    bool       `json:"mfa_enabled"`
	DeviceConnected            bool       `json:"totp_device_connected"`
	ConfiguredAt               *time.Time `json:"configured_at,omitempty"`
	RecoveryCodesRemaining     int        `json:"recovery_codes_remaining"`
	RecoveryCodesLastRotatedAt *time.Time `json:"recovery_codes_last_rotated_at,omitempty"`
	DeviceRotationPending      bool       `json:"device_rotation_pending"`
	DeviceRotationID           *int64     `json:"device_rotation_id,omitempty"`
	DeviceRotationExpiresAt    *time.Time `json:"device_rotation_expires_at,omitempty"`
}

type staffMFADeviceRotationStartRequest struct {
	CurrentPassword string `json:"current_password"`
	CurrentTOTP     string `json:"current_totp"`
}

type staffMFADeviceRotationStartResponse struct {
	RotationID int64     `json:"rotation_id"`
	TOTPSecret string    `json:"totp_secret"`
	TOTPUri    string    `json:"totp_uri"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type staffMFADeviceRotationCompleteRequest struct {
	RotationID int64  `json:"rotation_id"`
	NewTOTP    string `json:"new_totp"`
}

type staffMFADeviceRotationCancelRequest struct {
	RotationID int64 `json:"rotation_id"`
}

type staffMFARecoveryCodesRotateRequest struct {
	CurrentPassword string `json:"current_password"`
	CurrentTOTP     string `json:"current_totp"`
}

type staffMFARecoveryCodesResponse struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

type internalSessionValidateRequest struct {
	SessionToken string `json:"session_token"`
}

type internalSessionIdentityResponse struct {
	StaffID            int64     `json:"staff_id"`
	DisplayName        string    `json:"display_name"`
	Email              string    `json:"email"`
	Roles                  []string  `json:"roles"`
	Permissions             []string  `json:"permissions"`
	AuthorizationRevision  int64     `json:"authorization_revision"`
	ExpiresAt               time.Time `json:"expires_at"`
	MustChangePassword bool      `json:"must_change_password"`
	MFAAuthenticated   bool      `json:"mfa_authenticated"`
}
