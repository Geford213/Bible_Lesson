package api

import (
	"context"
	"time"
)

type StaffAccount struct {
	ID                        int64
	DisplayName               string
	Email                     string
	AccountStatus             string
	Roles                     []string
	MustChangePassword        bool
	MFAEnabled                bool
	MFALastResetAt            *time.Time
	MFALastResetByDisplayName *string
	CreatedAt                 time.Time
}

type CreateStaffAccountCommand struct {
	ActorID     int64
	DisplayName string
	Email       string
	InitialRole string
}

type CreatedStaffAccount struct {
	Account           StaffAccount
	TemporaryPassword string
}

type StaffAccountAdministration interface {
	ListStaffAccounts(context.Context, int64) ([]StaffAccount, error)
	CreateStaffAccount(context.Context, CreateStaffAccountCommand) (CreatedStaffAccount, error)
	SetAccountStatus(context.Context, int64, int64, string) error
	ResetPassword(context.Context, int64, int64) (string, error)
}

type StaffRoleAdministration interface {
	AssignStaffRole(context.Context, int64, int64, string) error
	RevokeStaffRole(context.Context, int64, int64, string) error
}

type StaffMFAStatus struct {
	Enabled                    bool
	DeviceConnected            bool
	ConfiguredAt               *time.Time
	RecoveryCodesRemaining     int
	RecoveryCodesLastRotatedAt *time.Time
	DeviceRotationPending      bool
	DeviceRotationID           *int64
	DeviceRotationExpiresAt    *time.Time
}

type StartStaffMFADeviceRotationCommand struct {
	StaffID         int64
	SessionToken    string
	CurrentPassword string
	CurrentTOTP     string
}

type StaffMFADeviceRotation struct {
	RotationID int64
	TOTPSecret string
	TOTPUri    string
	ExpiresAt  time.Time
}

type CompleteStaffMFADeviceRotationCommand struct {
	StaffID      int64
	RotationID   int64
	SessionToken string
	NewTOTP      string
}

type CancelStaffMFADeviceRotationCommand struct {
	StaffID      int64
	RotationID   int64
	SessionToken string
}

type RotateStaffMFARecoveryCodesCommand struct {
	StaffID         int64
	SessionToken    string
	CurrentPassword string
	CurrentTOTP     string
}

type ResetStaffMFACommand struct {
	ActorID           int64
	TargetID          int64
	SessionToken      string
	CurrentPassword   string
	CurrentTOTP       string
	ConfirmationEmail string
	Reason            string
}

type StaffMFAAdministration interface {
	GetStatus(context.Context, int64) (StaffMFAStatus, error)
	StartDeviceRotation(context.Context, StartStaffMFADeviceRotationCommand) (StaffMFADeviceRotation, error)
	CompleteDeviceRotation(context.Context, CompleteStaffMFADeviceRotationCommand) ([]string, error)
	CancelDeviceRotation(context.Context, CancelStaffMFADeviceRotationCommand) error
	RotateRecoveryCodes(context.Context, RotateStaffMFARecoveryCodesCommand) ([]string, error)
	ResetStaffMFA(context.Context, ResetStaffMFACommand) error
}

// Services is a neutral bundle for injecting the module's public use-case
// facades into inbound adapters. Implementations remain private to the module.
type Services struct {
	StaffAuthentication StaffAuthentication
	StaffPasswords      StaffPasswordChange
	StudentIdentity     StudentIdentityService
	StudentAccess       StudentAccessService
	StudentSessions     StudentSessionService
	StaffAccounts       StaffAccountAdministration
	StaffRoles          StaffRoleAdministration
	StaffMFA            StaffMFAAdministration
	StaffAudit          StaffAuditAdministration
}
