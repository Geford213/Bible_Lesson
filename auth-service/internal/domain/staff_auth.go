package domain

import "time"

// StaffCredentials contains only the fields required to verify staff login.
type StaffCredentials struct {
	ID                 int64
	AuthVersion        int64
	AuthorizationRevision int64
	DisplayName        string
	Email              string
	PasswordHash       string
	AccountStatus      string
	MustChangePassword bool
	MFAEnabled         bool
	Roles              []string
	Permissions        []string
}

// StaffSession contains token digests intended for persistent storage.
type StaffSession struct {
	StaffID       int64
	TokenHash     [32]byte
	CSRFTokenHash [32]byte
	ExpiresAt     time.Time
	UserAgent     string
	IPAddress     string
}

// StaffSessionInfo is a safe, non-secret view of one of the authenticated user's
// active sessions. Token and CSRF digests are intentionally never exposed.
type StaffSessionInfo struct {
	ID         int64     `json:"id"`
	UserAgent  string    `json:"user_agent"`
	IPAddress  string    `json:"ip_address,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	IsCurrent  bool      `json:"is_current"`
}

// StaffSessionIdentity is the non-secret identity associated with a valid staff session.
// Roles contains current, active assignments; raw session and CSRF tokens are never included.
type StaffSessionIdentity struct {
	StaffID            int64
	DisplayName        string
	Email              string
	Roles              []string
	Permissions        []string
	AuthorizationRevision int64
	CSRFTokenHash      [32]byte
	ExpiresAt          time.Time
	LastSeenAt         time.Time
	MustChangePassword bool
	MFAAuthenticated   bool
}

// StaffMFAChallenge is a short-lived, single-use password-authenticated MFA challenge.
type StaffMFAChallenge struct {
	StaffID                 int64
	AuthVersion             int64
	Type                    string
	PendingSecretCiphertext []byte
	ExpiresAt               time.Time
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

type StaffMFADeviceRotation struct {
	ID                      int64
	StaffID                 int64
	PendingSecretCiphertext []byte
	ExpiresAt               time.Time
	Attempts                int
}

type StaffAuthorizationSnapshot struct {
	StaffID                  int64    `json:"staff_id"`
	AccountStatus            string   `json:"account_status"`
	AuthorizationRevision    int64    `json:"authorization_revision"`
	CommandResultingRevision int64    `json:"-"`
	Roles                    []string `json:"roles"`
	Permissions              []string `json:"permissions"`
	LoginEmail               string   `json:"-"`
}

type StaffRoleDefinition struct {
	Code        string   `json:"role_code"`
	Permissions []string `json:"permissions"`
}
