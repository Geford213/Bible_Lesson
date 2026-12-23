package cryptoadapter

import "github.com/Quantum103/Telegramm-Bot/backend/internal/auth"

// Passwords adapts the project's established PBKDF2-HMAC-SHA256 password
// format. Keeping the implementation here prevents Application from depending
// on the legacy auth package and preserves compatibility with stored hashes.
type Passwords struct{}

func (Passwords) HashPassword(password string) (string, error) {
	return auth.HashPassword(password)
}

func (Passwords) VerifyPassword(password, encodedHash string) (bool, error) {
	return auth.VerifyPassword(password, encodedHash)
}
