package domain

import "time"

// StaffAccount is the non-secret staff account projection used inside the
// Identity & Access module. Password hashes and session material are kept in
// dedicated types and never included in this projection.
type StaffAccount struct {
	ID                        StaffID
	DisplayName               string
	Email                     string
	Status                    AccountStatus
	Roles                     []StaffRole
	MustChangePassword        bool
	MFAEnabled                bool
	MFALastResetAt            *time.Time
	MFALastResetByDisplayName *string
	CreatedAt                 time.Time
}

// NewStaffAccount contains the already-hashed password required by the
// persistence port. Plaintext passwords must not cross the repository boundary.
type NewStaffAccount struct {
	DisplayName  string
	Email        string
	PasswordHash string
	InitialRole  StaffRole
}

// StaffCredentials is a narrow, sensitive projection used only to authenticate
// or reauthenticate a staff member. PasswordHash must never leave the module.
type StaffCredentials struct {
	ID                 StaffID
	AuthVersion        int64
	DisplayName        string
	Email              string
	PasswordHash       string
	Status             AccountStatus
	MustChangePassword bool
	MFAEnabled         bool
	Roles              []StaffRole
}

// StaffPrincipal is the authenticated, non-secret identity used by application
// policies. It contains current role assignments, not session tokens.
type StaffPrincipal struct {
	ID                 StaffID
	DisplayName        string
	Email              string
	Roles              []StaffRole
	MustChangePassword bool
	MFAAuthenticated   bool
}

func (p StaffPrincipal) HasRole(role StaffRole) bool {
	for _, assigned := range p.Roles {
		if assigned == role {
			return true
		}
	}
	return false
}

// StaffSession stores token digests only. Raw session and CSRF tokens must
// never be persisted.
type StaffSession struct {
	StaffID       StaffID
	AuthVersion   int64
	TokenHash     [32]byte
	CSRFTokenHash [32]byte
	ExpiresAt     time.Time
	UserAgent     string
	IPAddress     string
}

// StaffSessionState is the safe identity returned after a server-side session
// has been authenticated. CSRFTokenHash stays in the persistence/application
// boundary and is deliberately excluded from this public domain projection.
type StaffSessionState struct {
	Principal  StaffPrincipal
	ExpiresAt  time.Time
	LastSeenAt time.Time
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

// StaffMFAChallenge is a short-lived, single-use, password-authenticated
// challenge. PendingSecretCiphertext is opaque encrypted data, never a TOTP seed.
type StaffMFAChallenge struct {
	StaffID                 StaffID
	AuthVersion             int64
	Type                    MFAChallengeType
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

// StaffMFADeviceRotation keeps only an encrypted pending secret.
type StaffMFADeviceRotation struct {
	ID                      int64
	StaffID                 StaffID
	PendingSecretCiphertext []byte
	ExpiresAt               time.Time
	Attempts                int
}

// StaffMFAReset is a high-risk administrative command. The repository must
// recheck the actor's current administrator role, session, MFA freshness,
// target email, and last-usable-administrator invariant transactionally.
type StaffMFAReset struct {
	ActorID                  StaffID
	TargetID                 StaffID
	ActorSessionTokenHash    [32]byte
	ExpectedActorAuthVersion int64
	ConfirmationEmail        string
	Reason                   string
}

// StaffRoleChange identifies the actor, target and allow-listed role to change.
type StaffRoleChange struct {
	ActorID  StaffID
	TargetID StaffID
	Role     StaffRole
}
