package repository

import (
	"context"
	"errors"
	"testing"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReferralSystemTransactionRejectsStudentScopedContext(t *testing.T) {
	runner := &repositoryTransactionRunnerStub{}
	repo := &StaffManagementRepository{
		pool:         &pgxpool.Pool{},
		systemRunner: runner,
	}
	executor := &repositoryExecutorStub{}
	ambient := platformpostgres.WithStudentTransaction(context.Background(), executor, 73)
	workCalled := false

	err := repo.withinReferralSystemTransaction(ambient, func(context.Context, platformpostgres.Executor) error {
		workCalled = true
		return nil
	})
	if !errors.Is(err, ErrInvalidState) {
		t.Fatalf("withinReferralSystemTransaction() error = %v, want ErrInvalidState", err)
	}
	if runner.calls != 0 {
		t.Fatalf("system runner was called %d times for a Student transaction", runner.calls)
	}
	if workCalled {
		t.Fatal("referral redemption ran inside a Student-scoped transaction")
	}
}

func TestReferralSystemTransactionRejectsStudentRLSMarker(t *testing.T) {
	runner := &repositoryTransactionRunnerStub{}
	repo := &StaffManagementRepository{
		pool:         &pgxpool.Pool{},
		systemRunner: runner,
	}
	ctx := withStudentRLS(context.Background(), 73)
	workCalled := false

	err := repo.withinReferralSystemTransaction(ctx, func(context.Context, platformpostgres.Executor) error {
		workCalled = true
		return nil
	})
	if !errors.Is(err, ErrInvalidState) {
		t.Fatalf("withinReferralSystemTransaction() error = %v, want ErrInvalidState", err)
	}
	if runner.calls != 0 || workCalled {
		t.Fatal("student RLS context reached the system transaction runner")
	}
}
