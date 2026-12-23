package api

import (
	"context"
	"time"
)

type StudentIdentity struct {
	ID               int64
	TelegramID       int64
	DisplayName      string
	TelegramUsername *string
	PreferredName    *string
	AccountStatus    string
	RegisteredAt     time.Time
	LastActiveAt     *time.Time
	UpdatedAt        time.Time
}

type EnsureStudentCommand struct {
	TelegramID       int64
	DisplayName      string
	TelegramUsername *string
	PreferredName    *string
}

type UpdateStudentProfileCommand struct {
	StudentID        int64
	DisplayName      string
	TelegramUsername *string
	PreferredName    *string
}

// StudentIdentityService exposes only account/profile operations. It does not
// expose learning progress, curator assignment, labels or course enrollment.
type StudentIdentityService interface {
	EnsureByTelegramID(context.Context, EnsureStudentCommand) (StudentIdentity, error)
	GetByID(context.Context, int64) (StudentIdentity, error)
	GetByTelegramID(context.Context, int64) (StudentIdentity, error)
	UpdateProfile(context.Context, UpdateStudentProfileCommand) (StudentIdentity, error)
}

type VerifiedTelegramUser struct {
	ID           int64
	FirstName    string
	LastName     string
	Username     string
	PhotoURL     string
	LanguageCode string
}

type StudentSession struct {
	User      VerifiedTelegramUser
	ExpiresAt time.Time
}

type StudentSessionGrant struct {
	Token     string
	ExpiresAt time.Time
}

// StudentSessionService validates Telegram initData, prevents its replay and
// manages opaque server-side Mini App sessions. Raw initData and session tokens
// must never be logged or persisted.
type StudentSessionService interface {
	CreateFromInitData(context.Context, string) (StudentSessionGrant, error)
	AuthenticateSession(context.Context, string) (StudentSession, error)
	RevokeSession(context.Context, string) error
	RevokeAllForTelegramUser(context.Context, int64) error
}
