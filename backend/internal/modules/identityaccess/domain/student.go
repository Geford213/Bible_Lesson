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
	ID           TelegramUserID
	FirstName    string
	LastName     string
	Username     string
	PhotoURL     string
	LanguageCode string
}

// StudentSession is the verified Telegram identity bound to an opaque,
// server-side Mini App session.
type StudentSession struct {
	User      TelegramUser
	ExpiresAt time.Time
}
