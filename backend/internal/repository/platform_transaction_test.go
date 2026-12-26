package repository

import (
	"context"
	"strings"
	"testing"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type repositoryTransactionRunnerStub struct {
	ctx   context.Context
	calls int
}

func (runner *repositoryTransactionRunnerStub) Within(
	_ context.Context,
	work func(context.Context) error,
) error {
	runner.calls++
	return work(runner.ctx)
}

type repositoryExecutorStub struct {
	execCalls int
	querySQL  string
	queryArgs []any
}

func (executor *repositoryExecutorStub) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	executor.execCalls++
	executor.querySQL = sql
	executor.queryArgs = append([]any(nil), args...)
	return pgconn.CommandTag{}, nil
}

func (*repositoryExecutorStub) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (*repositoryExecutorStub) QueryRow(context.Context, string, ...any) pgx.Row {
	return nil
}

func TestWithinPlatformTransactionReusesAmbientExecutor(t *testing.T) {
	executor := &repositoryExecutorStub{}
	ambient := platformpostgres.WithStudentTransaction(context.Background(), executor, 42)
	ambientExecutor, ok := platformpostgres.ExecutorFromContext(ambient)
	if !ok {
		t.Fatal("ambient transaction Executor is missing")
	}
	runner := &repositoryTransactionRunnerStub{ctx: ambient}
	calls := 0

	err := withinPlatformTransaction(context.Background(), runner, func(_ context.Context, actual platformpostgres.Executor) error {
		calls++
		if actual != ambientExecutor {
			t.Fatal("transaction callback did not receive the ambient Executor")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("withinPlatformTransaction() error = %v", err)
	}
	if runner.calls != 1 || calls != 1 {
		t.Fatalf("runner/work calls = %d/%d, want 1/1", runner.calls, calls)
	}
	if executor.execCalls != 0 {
		t.Fatalf("unexpected SQL executed: %d calls", executor.execCalls)
	}
}

func TestWithStudentTransactionScopeSetsRLSAndAttachesScope(t *testing.T) {
	const studentID = int64(73)
	executor := &repositoryExecutorStub{}

	ctx, err := withStudentTransactionScope(context.Background(), executor, studentID)
	if err != nil {
		t.Fatalf("withStudentTransactionScope() error = %v", err)
	}
	if executor.execCalls != 1 {
		t.Fatalf("RLS setup calls = %d, want 1", executor.execCalls)
	}
	if !strings.Contains(executor.querySQL, "set_config('app.rls_student_id'") {
		t.Fatalf("RLS SQL = %q, want student RLS configuration", executor.querySQL)
	}
	if len(executor.queryArgs) != 1 || executor.queryArgs[0] != "73" {
		t.Fatalf("RLS arguments = %#v, want student ID", executor.queryArgs)
	}
	actualExecutor, actualStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx)
	contextExecutor, hasContextExecutor := platformpostgres.ExecutorFromContext(ctx)
	if !ok || !hasContextExecutor || actualExecutor != contextExecutor || actualStudentID != studentID {
		t.Fatal("student transaction scope was not attached to ambient Executor")
	}
}

func TestWithStudentTransactionScopeRejectsDifferentStudent(t *testing.T) {
	executor := &repositoryExecutorStub{}
	ambient := platformpostgres.WithStudentTransaction(context.Background(), executor, 73)
	ambientExecutor, ok := platformpostgres.ExecutorFromContext(ambient)
	if !ok {
		t.Fatal("ambient transaction Executor is missing")
	}

	_, err := withStudentTransactionScope(ambient, ambientExecutor, 74)
	if err != ErrInvalidState {
		t.Fatalf("withStudentTransactionScope() error = %v, want ErrInvalidState", err)
	}
	if executor.execCalls != 0 {
		t.Fatalf("RLS setup calls = %d, want 0 for mismatched scope", executor.execCalls)
	}
}
