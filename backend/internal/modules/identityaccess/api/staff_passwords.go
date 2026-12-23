package api

import "context"

type ChangeStaffPasswordCommand struct {
	StaffID         int64
	CurrentPassword string
	NewPassword     string
}

// StaffPasswordChange is the password-change use case. Authentication and
// session validity are established by the HTTP adapter before this is called.
type StaffPasswordChange interface {
	ChangePassword(context.Context, ChangeStaffPasswordCommand) error
}
