package repository

import (
	"context"
	"errors"
	"testing"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReferralSystemTransactionRejectsStudentScopedContext(t *testing.T) {
	runner := platformpostgres.NewTransactionRunner(nil)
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
	if workCalled {
		t.Fatal("referral redemption ran inside a Student-scoped transaction")
	}
}

func TestReferralSystemTransactionRejectsStudentRLSMarker(t *testing.T) {
	runner := platformpostgres.NewTransactionRunner(nil)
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
	if workCalled {
		t.Fatal("student RLS context reached the system transaction runner")
	}
}

func TestReferralSystemTransactionRejectsAmbientPlatformTransaction(t *testing.T) {
	pool := integrationPool(t)
	repo := NewStaffManagementRepository(pool)
	workCalled := false

	err := repo.systemRunner.Within(context.Background(), func(transactionCtx context.Context) error {
		return repo.withinReferralSystemTransaction(
			transactionCtx,
			func(context.Context, platformpostgres.Executor) error {
				workCalled = true
				return nil
			},
		)
	})
	if !errors.Is(err, ErrInvalidState) {
		t.Fatalf("withinReferralSystemTransaction() error = %v, want ErrInvalidState", err)
	}
	if workCalled {
		t.Fatal("referral redemption joined an ambient non-system Platform transaction")
	}
}

func TestReferralSystemTransactionReusesTrustedAmbientExecutor(t *testing.T) {
	pool := integrationPool(t)
	repo := NewStaffManagementRepository(pool)

	err := withinSystemPlatformTransaction(context.Background(), repo.systemRunner,
		func(transactionCtx context.Context, executor platformpostgres.Executor) error {
			outerExecutor, ok := platformpostgres.ExecutorFromContext(transactionCtx)
			if !ok || outerExecutor != executor {
				t.Fatal("outer trusted system Executor is missing from context")
			}

			return repo.withinReferralSystemTransaction(
				transactionCtx,
				func(nestedCtx context.Context, nestedExecutor platformpostgres.Executor) error {
					contextExecutor, ok := platformpostgres.ExecutorFromContext(nestedCtx)
					if !ok || contextExecutor != executor || nestedExecutor != executor {
						t.Fatal("referral redemption did not reuse the trusted ambient Executor")
					}
					return nil
				},
			)
		},
	)
	if err != nil {
		t.Fatalf("trusted referral transaction failed: %v", err)
	}
}

