package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type bootstrapAdministratorStoreStub struct {
	StaffAuthStore
	called       bool
	email        string
	passwordHash string
	created      bool
	err          error
}

func (s *bootstrapAdministratorStoreStub) EnsureBootstrapAdministrator(
	_ context.Context,
	email, passwordHash string,
) (bool, error) {
	s.called = true
	s.email = email
	s.passwordHash = passwordHash
	return s.created, s.err
}

type unsupportedBootstrapAdministratorStore struct {
	StaffAuthStore
}

func TestEnsureBootstrapAdministratorHashesPasswordAndNormalizesEmail(t *testing.T) {
	store := &bootstrapAdministratorStoreStub{created: true}
	svc := &StaffAuthService{store: store}

	created, err := svc.EnsureBootstrapAdministrator(
		context.Background(),
		"  Admin@Example.COM  ",
		"correct horse battery staple",
	)
	if err != nil {
		t.Fatalf("EnsureBootstrapAdministrator() error = %v", err)
	}
	if !created || !store.called {
		t.Fatalf("bootstrap not delegated: created=%v called=%v", created, store.called)
	}
	if store.email != "admin@example.com" {
		t.Fatalf("stored email = %q, want normalized email", store.email)
	}
	if store.passwordHash == "" || store.passwordHash == "correct horse battery staple" {
		t.Fatal("repository did not receive a password hash")
	}
	ok, err := auth.VerifyPassword("correct horse battery staple", store.passwordHash)
	if err != nil || !ok {
		t.Fatalf("stored password hash does not verify: ok=%v err=%v", ok, err)
	}
}

func TestEnsureBootstrapAdministratorAllowsEmptyCredentialsForExistingInstallations(t *testing.T) {
	store := &bootstrapAdministratorStoreStub{created: false}
	svc := &StaffAuthService{store: store}

	created, err := svc.EnsureBootstrapAdministrator(context.Background(), "", "")
	if err != nil {
		t.Fatalf("EnsureBootstrapAdministrator() error = %v", err)
	}
	if created || !store.called || store.email != "" || store.passwordHash != "" {
		t.Fatalf("empty bootstrap check mismatch: created=%v store=%+v", created, store)
	}
}

func TestEnsureBootstrapAdministratorRejectsPartialOrInvalidCredentials(t *testing.T) {
	tests := []struct {
		name, email, password string
	}{
		{name: "email only", email: "admin@example.com"},
		{name: "password only", password: "correct horse battery staple"},
		{name: "invalid email", email: "not-an-email", password: "correct horse battery staple"},
		{name: "short password", email: "admin@example.com", password: "short"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &bootstrapAdministratorStoreStub{}
			svc := &StaffAuthService{store: store}
			if _, err := svc.EnsureBootstrapAdministrator(context.Background(), tt.email, tt.password); err == nil {
				t.Fatal("expected invalid bootstrap configuration error")
			}
			if store.called {
				t.Fatal("repository must not be called for invalid credentials")
			}
		})
	}
}

func TestEnsureBootstrapAdministratorPropagatesRepositoryError(t *testing.T) {
	wantErr := errors.New("database unavailable")
	store := &bootstrapAdministratorStoreStub{err: wantErr}
	svc := &StaffAuthService{store: store}

	_, err := svc.EnsureBootstrapAdministrator(context.Background(), "admin@example.com", "correct horse battery staple")
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
}

func TestEnsureBootstrapAdministratorRequiresSupportedStore(t *testing.T) {
	svc := &StaffAuthService{store: unsupportedBootstrapAdministratorStore{}}
	if _, err := svc.EnsureBootstrapAdministrator(context.Background(), "", ""); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("error = %v, want invalid state", err)
	}
}
