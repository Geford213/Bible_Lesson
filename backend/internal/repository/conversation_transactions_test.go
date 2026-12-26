package repository

import (
	"context"
	"testing"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
)

func TestConversationTransactionRunnerSelectsScopedPool(t *testing.T) {
	runtimeRunner := &repositoryTransactionRunnerStub{}
	systemRunner := &repositoryTransactionRunnerStub{}
	repo := &ConversationRepository{runtimeRunner: runtimeRunner, systemRunner: systemRunner}
	if got := repo.transactionRunner(withStudentRLS(context.Background(), 51)); got != runtimeRunner {
		t.Fatal("student-scoped operations must use the runtime transaction runner")
	}
	if got := repo.transactionRunner(withSystemAccess(context.Background())); got != systemRunner {
		t.Fatal("trusted staff operations must use the system transaction runner")
	}
	if got := repo.transactionRunner(context.Background()); got != runtimeRunner {
		t.Fatal("unmarked operations must default to the runtime transaction runner")
	}
	conflicting := withSystemAccess(withStudentRLS(context.Background(), 51))
	if got := repo.transactionRunner(conflicting); got != nil {
		t.Fatal("conflicting student/system scopes must not select a transaction runner")
	}
}

func TestConversationStudentExecutorReusesAndValidatesAmbientScope(t *testing.T) {
	executor := &repositoryExecutorStub{}
	repo := &ConversationRepository{pool: newScopedPoolWithPools(nil, nil)}
	ambient := platformpostgres.WithStudentTransaction(context.Background(), executor, 73)
	expectedExecutor, ok := platformpostgres.ExecutorFromContext(ambient)
	if !ok {
		t.Fatal("ambient transaction Executor is missing")
	}
	queryCtx, actualExecutor, err := repo.executorForStudent(ambient, 73)
	if err != nil {
		t.Fatalf("executorForStudent() error = %v", err)
	}
	if actualExecutor != expectedExecutor {
		t.Fatal("student operation did not reuse the ambient restricted Executor")
	}
	contextExecutor, ok := platformpostgres.ExecutorFromContext(queryCtx)
	if !ok || contextExecutor != expectedExecutor {
		t.Fatal("student operation did not preserve the ambient transaction context")
	}
	if executor.execCalls != 0 {
		t.Fatalf("matching Student scope unexpectedly rebound RLS: %d Exec calls", executor.execCalls)
	}
	if _, _, err := repo.executorForStudent(ambient, 74); err != ErrInvalidState {
		t.Fatalf("mismatched Student scope error = %v, want ErrInvalidState", err)
	}
	if executor.execCalls != 0 {
		t.Fatalf("mismatched Student scope unexpectedly executed SQL: %d Exec calls", executor.execCalls)
	}
}

func TestConversationSystemExecutorRejectsStudentTransaction(t *testing.T) {
	executor := &repositoryExecutorStub{}
	repo := &ConversationRepository{pool: newScopedPoolWithPools(nil, nil)}
	ambient := platformpostgres.WithStudentTransaction(context.Background(), executor, 73)
	if _, _, err := repo.executorForSystem(ambient); err != ErrInvalidState {
		t.Fatalf("executorForSystem() error = %v, want ErrInvalidState", err)
	}
}
