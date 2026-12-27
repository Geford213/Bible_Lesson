package domain

import "time"

type StaffTelegramAccount struct {
	StaffID         int64
	DisplayName     string
	AccountStatus   string
	IsCurator       bool
	IsAdministrator bool
}

type StaffTelegramBindingStatus struct {
	Linked           bool    `json:"linked"`
	TelegramUsername *string `json:"telegram_username,omitempty"`
}

type StaffTelegramLinkToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}
