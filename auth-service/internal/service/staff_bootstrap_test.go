package service

import (
	"context"
	"testing"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type bootstrapStoreStub struct {
	StaffAuthStore
	email        string
	passwordHash string
	snapshot     domain.StaffAuthorizationSnapshot
	created      bool
	err          error
	called       bool
}

func (s *bootstrapStoreStub) BootstrapAdministrator(
	_ context.Context,
	email, passwordHash string,
) (domain.StaffAuthorizationSnapshot, bool, error) {
	s.called = true
	s.email = email
	s.passwordHash = passwordHash
	return s.snapshot, s.created, s.err
}

func TestBootstrapAdministratorNormalizesEmailAndHashesPassword(t *testing.T) {
	store := &bootstrapStoreStub{
		snapshot: domain.StaffAuthorizationSnapshot{
			StaffID:               42,
			AccountStatus:         "active",
			AuthorizationRevision: 2,
			LoginEmail:             "admin@localhost.test",
			Roles:                 []string{"administrator"},
			Permissions:           []string{"staff.manage"},
		},
		created: true,
	}
	service := &StaffAuthService{store: store}

	result, err := service.BootstrapAdministrator(
		context.Background(),
		" ADMIN@LOCALHOST.TEST ",
		"correct-horse-battery",
	)
	if err != nil {
		t.Fatalf("bootstrap administrator: %v", err)
	}
	if !store.called || store.email != "admin@localhost.test" {
		t.Fatalf("bootstrap store did not receive normalized email: called=%v email=%q", store.called, store.email)
	}
	valid, err := auth.VerifyPassword("correct-horse-battery", store.passwordHash)
	if err != nil || !valid {
		t.Fatalf("stored hash does not verify bootstrap password: valid=%v err=%v", valid, err)
	}
	if !result.Initialized || !result.Created || result.Snapshot.StaffID != 42 {
		t.Fatalf("unexpected bootstrap result: %+v", result)
	}
}

func TestBootstrapAdministratorRejectsInvalidCredentialsBeforeStoreCall(t *testing.T) {
	store := &bootstrapStoreStub{}
	service := &StaffAuthService{store: store}

	for _, testCase := range []struct {
		email    string
		password string
	}{
		{email: "", password: "correct-horse-battery"},
		{email: "not-an-email", password: "correct-horse-battery"},
		{email: "admin@localhost.test", password: "short"},
	} {
		if _, err := service.BootstrapAdministrator(context.Background(), testCase.email, testCase.password); err == nil {
			t.Fatalf("expected invalid bootstrap input to fail for email=%q", testCase.email)
		}
	}
	if store.called {
		t.Fatal("invalid bootstrap input reached the repository")
	}
}
