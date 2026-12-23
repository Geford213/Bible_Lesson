package cryptoadapter

import "github.com/Quantum103/Telegramm-Bot/backend/internal/auth"

// OpaqueTokens adapts the existing cryptographic token primitives to the
// Identity & Access token port. Tokens are random, URL-safe and 256 bits.
type OpaqueTokens struct{}

func (OpaqueTokens) NewToken() (string, [32]byte, error) {
	return auth.NewSessionToken()
}

func (OpaqueTokens) HashToken(token string) [32]byte {
	return auth.HashToken(token)
}
