package domain

import "time"

// Student is the identity/profile record owned by Identity & Access. Course
// enrollment, progress, curator assignment, labels and learning activity are
// intentionally outside this aggregate.
type Student struct {
	ID               StudentID
	TelegramID       TelegramUserID
	DisplayName      string
	TelegramUsername *string
	PreferredName    *string
	Status           AccountStatus
	RegisteredAt     time.Time
	LastActiveAt     *time.Time
	UpdatedAt        time.Time
}

type EnsureStudent struct {
	TelegramID       TelegramUserID
	DisplayName      string
	TelegramUsername *string
	PreferredName    *string
}

type UpdateStudentProfile struct {
	StudentID        StudentID
	DisplayName      string
	TelegramUsername *string
	PreferredName    *string
}

// TelegramUser contains the verified fields required to establish a Mini App
// identity. Its ID is the stable key; optional names and username are profile data.
type TelegramUser struct {
	ID           TelegramUserID `json:"id"`
	FirstName    string          `json:"first_name"`
	LastName     string          `json:"last_name"`
	Username     string          `json:"username"`
	PhotoURL     string          `json:"photo_url,omitempty"`
	LanguageCode string          `json:"language_code,omitempty"`
}

// VerifiedTelegramInitData is produced only after signature verification.
// ReplayDigest is derived from Telegram's signed hash and is never the raw initData.
type VerifiedTelegramInitData struct {
	User         TelegramUser
	AuthDate     time.Time
	ReplayDigest [32]byte
}

// StudentSession is the verified Telegram identity bound to an opaque,
// server-side Mini App session.
type StudentSession struct {
	User      TelegramUser
	ExpiresAt time.Time
}

// StudentSessionGrant carries the one-time raw cookie token to the inbound
// adapter. Persistence receives only the token digest.
type StudentSessionGrant struct {
	Token     string
	ExpiresAt time.Time
}
