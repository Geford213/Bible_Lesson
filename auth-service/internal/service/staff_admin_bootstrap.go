package service

import (
	"context"
	"fmt"
	"net/mail"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type bootstrapAdministratorStore interface {
	EnsureBootstrapAdministrator(context.Context, string, string) (bool, error)
}

// EnsureBootstrapAdministrator creates the first administrator exactly once.
// Empty credentials are intentionally passed to the repository so an existing
// installation can start without retaining the bootstrap secret in its .env.
func (s *StaffAuthService) EnsureBootstrapAdministrator(
	ctx context.Context,
	email, password string,
) (bool, error) {
	if s == nil || s.store == nil {
		return false, domain.ErrInvalidState
	}
	store, ok := s.store.(bootstrapAdministratorStore)
	if !ok {
		return false, domain.ErrInvalidState
	}

	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" && password == "" {
		return store.EnsureBootstrapAdministrator(ctx, "", "")
	}
	if email == "" || password == "" || len(email) > 254 {
		return false, domain.ErrInvalidInput
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return false, domain.ErrInvalidInput
	}

	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return false, fmt.Errorf("hash initial administrator password: %w", err)
	}
	return store.EnsureBootstrapAdministrator(ctx, email, passwordHash)
}
