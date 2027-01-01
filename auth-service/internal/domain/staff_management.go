package domain

import "time"

// StaffManagementAccount is the safe Auth-owned management-directory projection.
// It deliberately excludes password hashes, MFA secrets, recovery codes and tokens.
type StaffManagementAccount struct {
	StaffID int64 `json:"staff_id"`
	Email string `json:"email"`
	AccountStatus string `json:"account_status"`
	MustChangePassword bool `json:"must_change_password"`
	MFAEnabled bool `json:"mfa_enabled"`
	MFALastResetAt *time.Time `json:"mfa_last_reset_at,omitempty"`
	MFALastResetBy string `json:"mfa_last_reset_by,omitempty"`
	Roles []string `json:"roles"`
	CreatedAt time.Time `json:"created_at"`
}
