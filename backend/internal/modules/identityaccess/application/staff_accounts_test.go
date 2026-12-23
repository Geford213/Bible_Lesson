package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type staffAccountRepositoryStub struct {
	listed       []domain.StaffAccount
	created      domain.NewStaffAccount
	createdBy    domain.StaffID
	createdAcct  domain.StaffAccount
	listErr      error
	createErr    error
	statusErr    error
	resetErr     error
	statusActor  domain.StaffID
	statusTarget domain.StaffID
	status       domain.AccountStatus
	resetHash    string
}

func (s *staffAccountRepositoryStub) ListStaffAccounts(context.Context, domain.StaffID) ([]domain.StaffAccount, error) {
	return s.listed, s.listErr
}

func (s *staffAccountRepositoryStub) CreateStaffAccount(
	_ context.Context,
	actorID domain.StaffID,
	params domain.NewStaffAccount,
) (domain.StaffAccount, error) {
	s.createdBy, s.created = actorID, params
	return s.createdAcct, s.createErr
}

func (s *staffAccountRepositoryStub) SetStaffAccountStatus(
	_ context.Context,
	actorID, targetID domain.StaffID,
	status domain.AccountStatus,
) error {
	s.statusActor, s.statusTarget, s.status = actorID, targetID, status
	return s.statusErr
}

func (s *staffAccountRepositoryStub) ResetStaffPassword(
	_ context.Context,
	_, _ domain.StaffID,
	passwordHash string,
) error {
	s.resetHash = passwordHash
	return s.resetErr
}

func (s *staffAccountRepositoryStub) ResetStaffMFA(context.Context, domain.StaffMFAReset) error {
	return nil
}

type staffHasherStub struct {
	hashCalls int
	verify    bool
	hashErr   error
	verifyErr error
}

func (s *staffHasherStub) HashPassword(password string) (string, error) {
	s.hashCalls++
	if s.hashErr != nil {
		return "", s.hashErr
	}
	return "hash:" + password, nil
}

func (s *staffHasherStub) VerifyPassword(password, encodedHash string) (bool, error) {
	if s.verifyErr != nil {
		return false, s.verifyErr
	}
	return s.verify && password == "current" && encodedHash == "stored-hash", nil
}

type staffTokenStub struct {
	token string
	hash  [32]byte
	err   error
}

func (s staffTokenStub) NewToken() (string, [32]byte, error) {
	return s.token, s.hash, s.err
}
func (s staffTokenStub) HashToken(string) [32]byte { return s.hash }

func TestCreateStaffAccountNormalizesAndHashesTemporaryPassword(t *testing.T) {
	repository := &staffAccountRepositoryStub{
		createdAcct: domain.StaffAccount{
			ID: 19, DisplayName: "Ada Lovelace", Email: "ada@example.com",
			Status: domain.AccountStatusActive, Roles: []domain.StaffRole{domain.StaffRoleCurator},
			MustChangePassword: true,
		},
	}
	hasher := &staffHasherStub{}
	service := NewStaffAccountService(repository, hasher, staffTokenStub{token: "temporary-secret"})

	account, temporaryPassword, err := service.CreateStaffAccount(
		context.Background(),
		7,
		"  Ada Lovelace ",
		" ADA@EXAMPLE.COM ",
		domain.StaffRoleCurator,
	)
	if err != nil {
		t.Fatalf("CreateStaffAccount() error = %v", err)
	}
	if temporaryPassword != "temporary-secret" {
		t.Fatalf("temporary password = %q", temporaryPassword)
	}
	if repository.createdBy != 7 || repository.created.DisplayName != "Ada Lovelace" ||
		repository.created.Email != "ada@example.com" || repository.created.PasswordHash != "hash:temporary-secret" ||
		repository.created.InitialRole != domain.StaffRoleCurator {
		t.Fatalf("unexpected repository command: %+v", repository.created)
	}
	if hasher.hashCalls != 1 || account.ID != 19 || !account.MustChangePassword {
		t.Fatalf("unexpected result: account=%+v hashCalls=%d", account, hasher.hashCalls)
	}
}

func TestCreateStaffAccountRejectsInvalidInputBeforeGeneratingPassword(t *testing.T) {
	repository := &staffAccountRepositoryStub{}
	hasher := &staffHasherStub{}
	service := NewStaffAccountService(repository, hasher, staffTokenStub{token: "temporary-secret"})

	testCases := []struct {
		name      string
		actor     domain.StaffID
		nameValue string
		email     string
		role      domain.StaffRole
	}{
		{name: "invalid actor", actor: 0, nameValue: "Ada", email: "ada@example.com", role: domain.StaffRoleCurator},
		{name: "invalid email", actor: 7, nameValue: "Ada", email: "not-an-email", role: domain.StaffRoleCurator},
		{name: "invalid role", actor: 7, nameValue: "Ada", email: "ada@example.com", role: "owner"},
		{name: "empty name", actor: 7, nameValue: "  ", email: "ada@example.com", role: domain.StaffRoleCurator},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, _, err := service.CreateStaffAccount(
				context.Background(), testCase.actor, testCase.nameValue, testCase.email, testCase.role,
			); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("CreateStaffAccount() error = %v, want ErrInvalidInput", err)
			}
		})
	}
	if hasher.hashCalls != 0 {
		t.Fatalf("password hasher called %d times for invalid requests", hasher.hashCalls)
	}
}

func TestSetAccountStatusRejectsSelfDeactivationAndUnknownStatus(t *testing.T) {
	repository := &staffAccountRepositoryStub{}
	service := NewStaffAccountService(repository, &staffHasherStub{}, staffTokenStub{token: "temporary-secret"})

	for _, testCase := range []struct {
		actor, target domain.StaffID
		status        domain.AccountStatus
	}{
		{actor: 7, target: 7, status: domain.AccountStatusInactive},
		{actor: 7, target: 8, status: "suspended"},
	} {
		if err := service.SetAccountStatus(context.Background(), testCase.actor, testCase.target, testCase.status); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("SetAccountStatus() error = %v, want ErrInvalidInput", err)
		}
	}
	if repository.statusTarget != 0 {
		t.Fatal("repository must not be called for invalid status changes")
	}
}

func TestResetPasswordReturnsOnlyAfterRepositoryAcceptsHash(t *testing.T) {
	repository := &staffAccountRepositoryStub{}
	service := NewStaffAccountService(repository, &staffHasherStub{}, staffTokenStub{token: "new-temporary-secret"})

	password, err := service.ResetPassword(context.Background(), 7, 9)
	if err != nil {
		t.Fatalf("ResetPassword() error = %v", err)
	}
	if password != "new-temporary-secret" || repository.resetHash != "hash:new-temporary-secret" {
		t.Fatalf("password=%q hash=%q", password, repository.resetHash)
	}

	repository.resetErr = domain.ErrInvalidState
	if password, err := service.ResetPassword(context.Background(), 7, 9); !errors.Is(err, domain.ErrInvalidState) || password != "" {
		t.Fatalf("failed reset returned password=%q, error=%v", password, err)
	}
}
