package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type staffRoleRepositoryStub struct {
	assigned    domain.StaffRoleChange
	revoked     domain.StaffRoleChange
	assignErr   error
	revokeErr   error
	assignCalls int
	revokeCalls int
}

func (r *staffRoleRepositoryStub) AssignStaffRole(_ context.Context, change domain.StaffRoleChange) error {
	r.assignCalls++
	r.assigned = change
	return r.assignErr
}

func (r *staffRoleRepositoryStub) RevokeStaffRole(_ context.Context, change domain.StaffRoleChange) error {
	r.revokeCalls++
	r.revoked = change
	return r.revokeErr
}

func TestStaffRoleServiceDelegatesValidChanges(t *testing.T) {
	repository := &staffRoleRepositoryStub{}
	service := NewStaffRoleService(repository)
	change := domain.StaffRoleChange{
		ActorID: 1, TargetID: 2, Role: domain.StaffRoleCurator,
	}

	if err := service.AssignStaffRole(context.Background(), change); err != nil {
		t.Fatalf("AssignStaffRole() error = %v", err)
	}
	if repository.assignCalls != 1 || repository.assigned != change {
		t.Fatalf("assignment was not delegated correctly: calls=%d change=%+v", repository.assignCalls, repository.assigned)
	}

	if err := service.RevokeStaffRole(context.Background(), change); err != nil {
		t.Fatalf("RevokeStaffRole() error = %v", err)
	}
	if repository.revokeCalls != 1 || repository.revoked != change {
		t.Fatalf("revocation was not delegated correctly: calls=%d change=%+v", repository.revokeCalls, repository.revoked)
	}
}

func TestStaffRoleServiceRejectsInvalidAndSelfChanges(t *testing.T) {
	repository := &staffRoleRepositoryStub{}
	service := NewStaffRoleService(repository)
	cases := []domain.StaffRoleChange{
		{ActorID: 0, TargetID: 2, Role: domain.StaffRoleCurator},
		{ActorID: 1, TargetID: 0, Role: domain.StaffRoleCurator},
		{ActorID: 1, TargetID: 1, Role: domain.StaffRoleCurator},
		{ActorID: 1, TargetID: 2, Role: "unknown"},
	}
	for _, change := range cases {
		if err := service.AssignStaffRole(context.Background(), change); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("AssignStaffRole(%+v) error = %v, want ErrInvalidInput", change, err)
		}
		if err := service.RevokeStaffRole(context.Background(), change); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("RevokeStaffRole(%+v) error = %v, want ErrInvalidInput", change, err)
		}
	}
	if repository.assignCalls != 0 || repository.revokeCalls != 0 {
		t.Fatal("invalid changes must not reach repository")
	}
}

func TestStaffRoleServiceFailsClosedWithoutRepository(t *testing.T) {
	service := NewStaffRoleService(nil)
	change := domain.StaffRoleChange{ActorID: 1, TargetID: 2, Role: domain.StaffRoleCurator}
	if err := service.AssignStaffRole(context.Background(), change); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("AssignStaffRole() error = %v, want ErrInvalidState", err)
	}
	if err := service.RevokeStaffRole(context.Background(), change); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("RevokeStaffRole() error = %v, want ErrInvalidState", err)
	}
}
