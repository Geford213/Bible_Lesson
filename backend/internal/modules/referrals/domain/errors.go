package domain

import "errors"

var (
	ErrInvalidStudentID        = errors.New("referrals: student ID must be positive")
	ErrInvalidState            = errors.New("referrals: operation requires a matching student transaction")
	ErrInvalidCourseModePolicy = errors.New("referrals: invalid course mode policy")
)
