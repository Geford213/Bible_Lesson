package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type learningTransactionRunnerStub struct {
	calls int
}

func (runner *learningTransactionRunnerStub) Within(
	ctx context.Context,
	work func(context.Context) error,
) error {
	runner.calls++
	return work(ctx)
}

type learningExecutorStub struct {
	execCalls int
	execErr   error
}

func (executor *learningExecutorStub) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	executor.execCalls++
	return pgconn.CommandTag{}, executor.execErr
}

func (*learningExecutorStub) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (*learningExecutorStub) QueryRow(context.Context, string, ...any) pgx.Row {
	return nil
}

func TestStudentUnitOfWorkJoinsMatchingStudentTransaction(t *testing.T) {
	const studentID = int64(73)
	executor := &learningExecutorStub{}
	runner := &learningTransactionRunnerStub{}
	uow := &StudentUnitOfWork{
		runtimePool: &pgxpool.Pool{},
		runner:      runner,
	}
	ambientCtx := platformpostgres.WithStudentTransaction(context.Background(), executor, studentID)

	workCalls := 0
	err := uow.WithinStudent(ambientCtx, domain.StudentID(studentID), func(ctx context.Context) error {
		workCalls++
		actualExecutor, actualStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx)
		if !ok || actualStudentID != studentID || actualExecutor != executor {
			t.Fatal("student Unit of Work did not preserve the ambient transaction scope")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithinStudent() error = %v", err)
	}
	if runner.calls != 1 || workCalls != 1 {
		t.Fatalf("runner/work calls = %d/%d, want 1/1", runner.calls, workCalls)
	}
	if executor.execCalls != 0 {
		t.Fatalf("RLS was reset inside an existing student transaction %d times, want 0", executor.execCalls)
	}
}

func TestStudentUnitOfWorkRejectsDifferentAmbientStudent(t *testing.T) {
	const (
		ambientStudentID   = int64(73)
		requestedStudentID = int64(74)
	)
	executor := &learningExecutorStub{}
	runner := &learningTransactionRunnerStub{}
	uow := &StudentUnitOfWork{
		runtimePool: &pgxpool.Pool{},
		runner:      runner,
	}
	ambientCtx := platformpostgres.WithStudentTransaction(context.Background(), executor, ambientStudentID)
	workCalled := false

	err := uow.WithinStudent(ambientCtx, domain.StudentID(requestedStudentID), func(context.Context) error {
		workCalled = true
		return nil
	})
	if !errors.Is(err, ErrTransactionScope) {
		t.Fatalf("WithinStudent() error = %v, want ErrTransactionScope", err)
	}
	if workCalled {
		t.Fatal("student work ran with a mismatched ambient RLS identity")
	}
	if runner.calls != 1 {
		t.Fatalf("runner calls = %d, want 1", runner.calls)
	}
}

func TestCourseRunStoreJoinsMatchingStudentTransaction(t *testing.T) {
	const studentID = int64(91)
	executor := &learningExecutorStub{}
	runner := &learningTransactionRunnerStub{}
	store := &CourseRunStore{
		runtimePool: &pgxpool.Pool{},
		runner:      runner,
	}
	ambientCtx := platformpostgres.WithStudentTransaction(context.Background(), executor, studentID)

	workCalls := 0
	err := store.withStudentExecutor(ambientCtx, domain.StudentID(studentID), func(actual platformpostgres.Executor) error {
		workCalls++
		if actual != executor {
			t.Fatal("CourseRunStore did not reuse the ambient restricted Executor")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("withStudentExecutor() error = %v", err)
	}
	if runner.calls != 1 || workCalls != 1 {
		t.Fatalf("runner/work calls = %d/%d, want 1/1", runner.calls, workCalls)
	}
	if executor.execCalls != 0 {
		t.Fatalf("RLS was reset inside an existing student transaction %d times, want 0", executor.execCalls)
	}
}

func TestWithinStudentTransactionRejectsMissingExecutor(t *testing.T) {
	runner := &learningTransactionRunnerStub{}
	workCalled := false

	err := withinStudentTransaction(context.Background(), runner, domain.StudentID(10), func(context.Context, platformpostgres.Executor) error {
		workCalled = true
		return nil
	})
	if !errors.Is(err, ErrTransactionRequired) {
		t.Fatalf("withinStudentTransaction() error = %v, want ErrTransactionRequired", err)
	}
	if workCalled {
		t.Fatal("work ran without an ambient transaction Executor")
	}
}
