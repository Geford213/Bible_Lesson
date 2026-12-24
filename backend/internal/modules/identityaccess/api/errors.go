// Package api exposes the stable error vocabulary of Identity & Access.
//
// These aliases let inbound adapters classify failed use cases without
// importing the module's internal Domain package.
package api

import "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"

var (
	ErrInvalidCredentials    = domain.ErrInvalidCredentials
	ErrUnauthenticated       = domain.ErrUnauthenticated
	ErrInvalidSession        = domain.ErrInvalidSession
	ErrInvalidMiniAppSession = domain.ErrInvalidMiniAppSession
	ErrInvalidMFACode        = domain.ErrInvalidMFACode
	ErrNotFound              = domain.ErrNotFound
	ErrConflict              = domain.ErrConflict
	ErrInvalidInput          = domain.ErrInvalidInput
	ErrRateLimited           = domain.ErrRateLimited
	ErrInvalidState          = domain.ErrInvalidState
	ErrStudentInactive       = domain.ErrStudentInactive
	ErrInitDataReplay        = domain.ErrInitDataReplay
)
