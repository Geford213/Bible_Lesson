package domain

import "time"

// Student хранит профиль ученика. Telegram ID не заменяется изменяемым username.
type Student struct {
	ID               int64      `json:"id"`
	TelegramID       int64      `json:"telegram_id"`
	DisplayName      string     `json:"display_name"`
	TelegramUsername *string    `json:"telegram_username,omitempty"`
	PreferredName    *string    `json:"preferred_name,omitempty"`
	AccountStatus    string     `json:"account_status"`
	RegisteredAt     time.Time  `json:"registered_at"`
	LastActiveAt     *time.Time `json:"last_active_at,omitempty"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type CreateStudentParams struct {
	TelegramID       int64
	DisplayName      string
	TelegramUsername *string
	PreferredName    *string
}

type EnsureStudentParams = CreateStudentParams

type UpdateStudentProfileParams struct {
	StudentID        int64
	DisplayName      string
	TelegramUsername *string
	PreferredName    *string
}
