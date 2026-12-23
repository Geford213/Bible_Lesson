package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type staffCredentialRepositoryStub struct {
	credentials domain.StaffCredentials
	getErr      error
	updatedID   domain.StaffID
	updatedHash string
	updateErr   error
}

func (s *staffCredentialRepositoryStub) GetCredentialsByEmail(context.Context, string) (domain.StaffCredentials, error) {
	return s.credentials, s.getErr
}

func (s *staffCredentialRepositoryStub) GetCredentialsByID(context.Context, domain.StaffID) (domain.StaffCredentials, error) {
	return s.credentials, s.getErr
}

func (s *staffCredentialRepositoryStub) UpdatePasswordAndRevokeSessions(
	_ context.Context,
	staffID domain.StaffID,
	passwordHash string,
) error {
	s.updatedID, s.updatedHash = staffID, passwordHash
	return s.updateErr
}

func TestChangePasswordVerifiesAndStoresOnlyHash(t *testing.T) {
	repository := &staffCredentialRepositoryStub{
		credentials: domain.StaffCredentials{
			ID: 12, Status: domain.AccountStatusActive, PasswordHash: "stored-hash",
		},
	}
	hasher := &staffHasherStub{verify: true}
	service := NewStaffPasswordService(repository, hasher)

	if err := service.ChangePassword(context.Background(), 12, "current", "new-password"); err != nil {
		t.Fatalf("ChangePassword() error = %v", err)
	}
	if repository.updatedID != 12 || repository.updatedHash != "hash:new-password" || hasher.hashCalls != 1 {
		t.Fatalf("unexpected password update: id=%d hash=%q", repository.updatedID, repository.updatedHash)
	}
}

func TestChangePasswordRejectsBadCurrentPasswordAndInactiveAccount(t *testing.T) {
	repository := &staffCredentialRepositoryStub{
		credentials: domain.StaffCredentials{
			ID: 12, Status: domain.AccountStatusActive, PasswordHash: "stored-hash",
		},
	}
	hasher := &staffHasherStub{}
	service := NewStaffPasswordService(repository, hasher)

	if err := service.ChangePassword(context.Background(), 12, "wrong", "new-password"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong current password error = %v, want ErrInvalidCredentials", err)
	}
	if repository.updatedHash != "" {
		t.Fatal("password was changed despite failed verification")
	}

	repository.credentials.Status = domain.AccountStatusInactive
	hasher.verify = true
	if err := service.ChangePassword(context.Background(), 12, "current", "new-password"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("inactive account error = %v, want ErrInvalidCredentials", err)
	}
}

func TestChangePasswordRejectsWeakOrUnchangedPassword(t *testing.T) {
	service := NewStaffPasswordService(
		&staffCredentialRepositoryStub{},
		&staffHasherStub{},
	)
	for _, testCase := range []struct{ current, next string }{
		{current: "current", next: "short"},
		{current: "same-password", next: "same-password"},
		{current: "", next: "new-password"},
	} {
		if err := service.ChangePassword(context.Background(), 12, testCase.current, testCase.next); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ChangePassword(%q, %q) error = %v, want ErrInvalidInput", testCase.current, testCase.next, err)
		}
	}
}
