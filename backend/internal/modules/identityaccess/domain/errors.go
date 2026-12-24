package domain

import "errors"

var (
	ErrNotFound              = errors.New("identity access: resource not found")
	ErrConflict              = errors.New("identity access: state or uniqueness conflict")
	ErrInvalidInput          = errors.New("identity access: invalid input")
	ErrInvalidState          = errors.New("identity access: operation is not allowed in the current state")
	ErrStudentInactive       = errors.New("identity access: student account is not active")
	ErrRateLimited           = errors.New("identity access: rate limit exceeded")
	ErrUnauthenticated       = errors.New("identity access: unauthenticated")
	ErrInvalidCredentials    = errors.New("identity access: invalid credentials")
	ErrInvalidSession        = errors.New("identity access: invalid session")
	ErrInvalidMFACode        = errors.New("identity access: invalid or expired MFA code")
	ErrInitDataReplay        = errors.New("identity access: Telegram initData has already been exchanged")
	ErrInvalidMiniAppSession = errors.New("identity access: invalid Mini App session")
)
