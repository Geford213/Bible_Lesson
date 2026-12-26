package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeTransaction struct {
	commitErr          error
	rollbackErr        error
	commitCalls        int
	rollbackCalls      int
	rollbackContextErr error
	closed             bool
}

func (tx *fakeTransaction) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (tx *fakeTransaction) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (tx *fakeTransaction) QueryRow(context.Context, string, ...any) pgx.Row {
	return nil
}

func (tx *fakeTransaction) Commit(context.Context) error {
	tx.commitCalls++
	tx.closed = true
	return tx.commitErr
}

func (tx *fakeTransaction) Rollback(ctx context.Context) error {
	tx.rollbackCalls++
	tx.rollbackContextErr = ctx.Err()
	tx.closed = true
	return tx.rollbackErr
}

type fakeTransactionBeginner struct {
	beginErr   error
	beginCalls int
	options    []pgx.TxOptions
	queued     []*fakeTransaction
	created    []*fakeTransaction
}

func (beginner *fakeTransactionBeginner) begin(
	_ context.Context,
	options pgx.TxOptions,
) (transaction, error) {
	beginner.beginCalls++
	beginner.options = append(beginner.options, options)
	if beginner.beginErr != nil {
		return nil, beginner.beginErr
	}

	var tx *fakeTransaction
	if len(beginner.queued) > 0 {
		tx = beginner.queued[0]
		beginner.queued = beginner.queued[1:]
	} else {
		tx = &fakeTransaction{}
	}
	beginner.created = append(beginner.created, tx)
	return tx, nil
}

func newTestTransactionRunner(beginner *fakeTransactionBeginner) *TransactionRunner {
	runner := newTransactionRunner(beginner.begin)
	runner.retryDelay = time.Millisecond
	runner.maxRetryDelay = time.Millisecond
	runner.rollbackTimeout = 100 * time.Millisecond
	return runner
}

func TestTransactionRunnerCommitsSuccessfulCallback(t *testing.T) {
	tx := &fakeTransaction{}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)

	err := runner.Within(context.Background(), func(ctx context.Context) error {
		executor, ok := ExecutorFromContext(ctx)
		if !ok {
			t.Fatal("transaction executor is missing from callback context")
		}
		if _, isTransaction := executor.(pgx.Tx); isTransaction {
			t.Fatal("ExecutorFromContext exposed pgx.Tx through its dynamic type")
		}
		if !HasTransaction(ctx) {
			t.Fatal("HasTransaction must recognize a runner transaction")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Within() error = %v", err)
	}
	if beginner.beginCalls != 1 || tx.commitCalls != 1 || tx.rollbackCalls != 0 {
		t.Fatalf("begin/commit/rollback = %d/%d/%d, want 1/1/0",
			beginner.beginCalls, tx.commitCalls, tx.rollbackCalls)
	}
	if len(beginner.options) != 1 || beginner.options[0].IsoLevel != pgx.ReadCommitted {
		t.Fatalf("transaction options = %+v, want READ COMMITTED", beginner.options)
	}
	if !tx.closed {
		t.Fatal("successful transaction was not closed")
	}
}

func TestTransactionRunnerRollsBackCallbackError(t *testing.T) {
	callbackErr := errors.New("write failed")
	tx := &fakeTransaction{}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)

	err := runner.Within(context.Background(), func(context.Context) error {
		return callbackErr
	})

	var typedErr *CallbackError
	if !errors.As(err, &typedErr) || !errors.Is(err, callbackErr) {
		t.Fatalf("Within() error = %v, want CallbackError wrapping callback error", err)
	}
	if beginner.beginCalls != 1 || tx.commitCalls != 0 || tx.rollbackCalls != 1 {
		t.Fatalf("begin/commit/rollback = %d/%d/%d, want 1/0/1",
			beginner.beginCalls, tx.commitCalls, tx.rollbackCalls)
	}
	if !tx.closed {
		t.Fatal("failed transaction was not closed")
	}
}

func TestTransactionRunnerNestedCallJoinsExistingTransaction(t *testing.T) {
	tx := &fakeTransaction{}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)

	err := runner.Within(context.Background(), func(outerCtx context.Context) error {
		outerExecutor, ok := ExecutorFromContext(outerCtx)
		if !ok {
			t.Fatal("outer transaction executor is missing")
		}
		return runner.Within(outerCtx, func(innerCtx context.Context) error {
			innerExecutor, ok := ExecutorFromContext(innerCtx)
			if !ok || innerExecutor != outerExecutor {
				t.Fatal("nested call did not reuse the outer executor")
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("Within() error = %v", err)
	}
	if beginner.beginCalls != 1 || tx.commitCalls != 1 || tx.rollbackCalls != 0 {
		t.Fatalf("begin/commit/rollback = %d/%d/%d, want 1/1/0",
			beginner.beginCalls, tx.commitCalls, tx.rollbackCalls)
	}
}

func TestTransactionRunnerJoinsExistingStudentUnitOfWork(t *testing.T) {
	tx := &fakeTransaction{}
	studentID := int64(73)
	studentCtx := WithStudentTransaction(context.Background(), tx, studentID)
	beginner := &fakeTransactionBeginner{}
	runner := newTestTransactionRunner(beginner)

	executor, actualStudentID, ok := StudentTransactionFromContext(studentCtx)
	if !ok || actualStudentID != studentID {
		t.Fatal("StudentTransactionFromContext compatibility was not preserved")
	}
	if _, isTransaction := executor.(pgx.Tx); isTransaction {
		t.Fatal("StudentTransactionFromContext exposed pgx.Tx through its dynamic type")
	}
	contextExecutor, ok := ExecutorFromContext(studentCtx)
	if !ok || contextExecutor != executor {
		t.Fatal("ExecutorFromContext did not reuse the student transaction executor")
	}
	if !HasTransaction(studentCtx) {
		t.Fatal("HasTransaction did not recognize the student Unit of Work")
	}

	callbackCalls := 0
	err := runner.Within(studentCtx, func(ctx context.Context) error {
		callbackCalls++
		executor, ok := ExecutorFromContext(ctx)
		if !ok || executor != contextExecutor {
			t.Fatal("runner did not expose the existing student executor")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Within() error = %v", err)
	}
	if callbackCalls != 1 || beginner.beginCalls != 0 {
		t.Fatalf("callback/begin calls = %d/%d, want 1/0", callbackCalls, beginner.beginCalls)
	}
	if tx.commitCalls != 0 || tx.rollbackCalls != 0 {
		t.Fatalf("student transaction lifecycle was taken over: commit=%d rollback=%d",
			tx.commitCalls, tx.rollbackCalls)
	}
}

func TestTransactionRunnerRetriesDeadlockAndSerializationFailure(t *testing.T) {
	for _, sqlState := range []string{"40P01", "40001"} {
		t.Run(sqlState, func(t *testing.T) {
			first := &fakeTransaction{}
			second := &fakeTransaction{}
			beginner := &fakeTransactionBeginner{
				queued: []*fakeTransaction{first, second},
			}
			runner := newTestTransactionRunner(beginner)
			callbackCalls := 0

			err := runner.Within(context.Background(), func(context.Context) error {
				callbackCalls++
				if callbackCalls == 1 {
					return &pgconn.PgError{Code: sqlState}
				}
				return nil
			})
			if err != nil {
				t.Fatalf("Within() error = %v", err)
			}
			if callbackCalls != 2 || beginner.beginCalls != 2 {
				t.Fatalf("callback/begin calls = %d/%d, want 2/2",
					callbackCalls, beginner.beginCalls)
			}
			if first.rollbackCalls != 1 || first.commitCalls != 0 || !first.closed {
				t.Fatalf("first attempt lifecycle = rollback:%d commit:%d closed:%v",
					first.rollbackCalls, first.commitCalls, first.closed)
			}
			if second.commitCalls != 1 || second.rollbackCalls != 0 || !second.closed {
				t.Fatalf("second attempt lifecycle = commit:%d rollback:%d closed:%v",
					second.commitCalls, second.rollbackCalls, second.closed)
			}
		})
	}
}

func TestTransactionRunnerDoesNotRetryOtherCallbackErrors(t *testing.T) {
	tx := &fakeTransaction{}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)
	callbackErr := &pgconn.PgError{Code: "23505"}

	err := runner.Within(context.Background(), func(context.Context) error {
		return callbackErr
	})
	if !errors.Is(err, callbackErr) {
		t.Fatalf("Within() error = %v, want original PostgreSQL error", err)
	}
	if beginner.beginCalls != 1 || tx.rollbackCalls != 1 || tx.commitCalls != 0 {
		t.Fatalf("begin/rollback/commit = %d/%d/%d, want 1/1/0",
			beginner.beginCalls, tx.rollbackCalls, tx.commitCalls)
	}
}

func TestTransactionRunnerDoesNotRetryCommitError(t *testing.T) {
	tx := &fakeTransaction{commitErr: &pgconn.PgError{Code: "40001"}}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)

	err := runner.Within(context.Background(), func(context.Context) error {
		return nil
	})
	var unknownErr *CommitOutcomeUnknownError
	if !errors.As(err, &unknownErr) || !errors.Is(err, tx.commitErr) {
		t.Fatalf("Within() error = %v, want CommitOutcomeUnknownError", err)
	}
	if beginner.beginCalls != 1 || tx.commitCalls != 1 || tx.rollbackCalls != 0 {
		t.Fatalf("begin/commit/rollback = %d/%d/%d, want 1/1/0",
			beginner.beginCalls, tx.commitCalls, tx.rollbackCalls)
	}
}

func TestTransactionRunnerReturnsRollbackErrorWithoutRetry(t *testing.T) {
	callbackErr := &pgconn.PgError{Code: "40P01"}
	rollbackErr := errors.New("rollback transport failure")
	tx := &fakeTransaction{rollbackErr: rollbackErr}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)

	err := runner.Within(context.Background(), func(context.Context) error {
		return callbackErr
	})
	var typedErr *RollbackError
	if !errors.As(err, &typedErr) ||
		!errors.Is(err, callbackErr) ||
		!errors.Is(err, rollbackErr) {
		t.Fatalf("Within() error = %v, want RollbackError containing both causes", err)
	}
	if beginner.beginCalls != 1 || tx.rollbackCalls != 1 || tx.commitCalls != 0 {
		t.Fatalf("begin/rollback/commit = %d/%d/%d, want 1/1/0",
			beginner.beginCalls, tx.rollbackCalls, tx.commitCalls)
	}
}

func TestTransactionRunnerRollsBackAndRepanics(t *testing.T) {
	tx := &fakeTransaction{}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)

	func() {
		defer func() {
			recovered := recover()
			if recovered != "callback panic" {
				t.Fatalf("recovered panic = %v, want callback panic", recovered)
			}
		}()
		_ = runner.Within(context.Background(), func(context.Context) error {
			panic("callback panic")
		})
	}()

	if beginner.beginCalls != 1 || tx.rollbackCalls != 1 || tx.commitCalls != 0 || !tx.closed {
		t.Fatalf("begin/rollback/commit/closed = %d/%d/%d/%v, want 1/1/0/true",
			beginner.beginCalls, tx.rollbackCalls, tx.commitCalls, tx.closed)
	}
	if tx.rollbackContextErr != nil {
		t.Fatalf("rollback inherited request cancellation: %v", tx.rollbackContextErr)
	}
}

func TestTransactionRunnerCancellationStopsRetryAndRollsBack(t *testing.T) {
	tx := &fakeTransaction{}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := runner.Within(ctx, func(context.Context) error {
		cancel()
		return &pgconn.PgError{Code: "40P01"}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Within() error = %v, want context cancellation", err)
	}
	if beginner.beginCalls != 1 || tx.rollbackCalls != 1 || tx.commitCalls != 0 || !tx.closed {
		t.Fatalf("begin/rollback/commit/closed = %d/%d/%d/%v, want 1/1/0/true",
			beginner.beginCalls, tx.rollbackCalls, tx.commitCalls, tx.closed)
	}
	if tx.rollbackContextErr != nil {
		t.Fatalf("rollback inherited request cancellation: %v", tx.rollbackContextErr)
	}
}

func TestTransactionRunnerRejectsInvalidArguments(t *testing.T) {
	runner := newTestTransactionRunner(&fakeTransactionBeginner{})

	if err := runner.Within(nil, func(context.Context) error { return nil }); !errors.Is(err, ErrNilTransactionContext) {
		t.Fatalf("Within(nil, callback) error = %v", err)
	}
	if err := runner.Within(context.Background(), nil); !errors.Is(err, ErrNilTransactionCallback) {
		t.Fatalf("Within(ctx, nil) error = %v", err)
	}
	if err := NewTransactionRunner(nil).Within(context.Background(), func(context.Context) error {
		return nil
	}); !errors.Is(err, ErrTransactionRunnerUnavailable) {
		t.Fatalf("Within() without a pool error = %v", err)
	}
}

func TestTransactionRunnerReturnsTypedBeginError(t *testing.T) {
	beginErr := errors.New("pool unavailable")
	beginner := &fakeTransactionBeginner{beginErr: beginErr}
	runner := newTestTransactionRunner(beginner)

	err := runner.Within(context.Background(), func(context.Context) error {
		t.Fatal("callback must not run when Begin fails")
		return nil
	})
	var typedErr *BeginError
	if !errors.As(err, &typedErr) || !errors.Is(err, beginErr) {
		t.Fatalf("Within() error = %v, want BeginError wrapping Begin failure", err)
	}
	if beginner.beginCalls != 1 {
		t.Fatalf("Begin calls = %d, want 1", beginner.beginCalls)
	}
}

func TestTransactionRunnerDoesNotLeakTransactions(t *testing.T) {
	success := &fakeTransaction{}
	callbackFailure := &fakeTransaction{}
	beginner := &fakeTransactionBeginner{
		queued: []*fakeTransaction{success, callbackFailure},
	}
	runner := newTestTransactionRunner(beginner)

	if err := runner.Within(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("successful Within() error = %v", err)
	}
	callbackErr := errors.New("expected failure")
	err := runner.Within(context.Background(), func(context.Context) error { return callbackErr })
	if !errors.Is(err, callbackErr) {
		t.Fatalf("failed Within() error = %v", err)
	}

	for i, tx := range beginner.created {
		if !tx.closed {
			t.Errorf("transaction %d was left open", i)
		}
		if tx.commitCalls+tx.rollbackCalls != 1 {
			t.Errorf("transaction %d was finalized %d times, want exactly once",
				i, tx.commitCalls+tx.rollbackCalls)
		}
	}
}

func TestTransactionRunnerCapsRetryAttempts(t *testing.T) {
	beginner := &fakeTransactionBeginner{}
	runner := newTestTransactionRunner(beginner)
	callbackCalls := 0

	err := runner.Within(context.Background(), func(context.Context) error {
		callbackCalls++
		return &pgconn.PgError{Code: "40001"}
	})
	var callbackErr *CallbackError
	if !errors.As(err, &callbackErr) {
		t.Fatalf("Within() error = %v, want final CallbackError", err)
	}
	wantAttempts := defaultTransactionMaxRetries + 1
	if callbackCalls != wantAttempts || beginner.beginCalls != wantAttempts {
		t.Fatalf("callback/begin attempts = %d/%d, want %d",
			callbackCalls, beginner.beginCalls, wantAttempts)
	}
	for i, tx := range beginner.created {
		if tx.rollbackCalls != 1 || tx.commitCalls != 0 || !tx.closed {
			t.Errorf("attempt %d lifecycle = rollback:%d commit:%d closed:%v, want 1/0/true",
				i, tx.rollbackCalls, tx.commitCalls, tx.closed)
		}
	}
}

func TestTransactionRunnerRetryDelayIsBounded(t *testing.T) {
	runner := newTransactionRunner(nil)
	runner.retryDelay = 80 * time.Millisecond
	runner.maxRetryDelay = 100 * time.Millisecond

	tests := []struct {
		retry int
		want  time.Duration
	}{
		{retry: 0, want: 80 * time.Millisecond},
		{retry: 1, want: 100 * time.Millisecond},
		{retry: 2, want: 100 * time.Millisecond},
	}
	for _, test := range tests {
		if got := runner.retryDelayFor(test.retry); got != test.want {
			t.Errorf("retryDelayFor(%d) = %s, want %s", test.retry, got, test.want)
		}
	}
}

func TestTransactionRunnerStopsBeforeJoiningCanceledStudentTransaction(t *testing.T) {
	tx := &fakeTransaction{}
	ctx, cancel := context.WithCancel(context.Background())
	studentCtx := WithStudentTransaction(ctx, tx, 73)
	cancel()

	beginner := &fakeTransactionBeginner{}
	runner := newTestTransactionRunner(beginner)
	callbackCalls := 0

	err := runner.Within(studentCtx, func(context.Context) error {
		callbackCalls++
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Within() error = %v, want context cancellation", err)
	}
	if callbackCalls != 0 || beginner.beginCalls != 0 {
		t.Fatalf("callback/begin calls = %d/%d, want 0/0", callbackCalls, beginner.beginCalls)
	}
	if tx.commitCalls != 0 || tx.rollbackCalls != 0 {
		t.Fatalf("existing transaction lifecycle was taken over: commit=%d rollback=%d",
			tx.commitCalls, tx.rollbackCalls)
	}
}

func TestTransactionRunnerRollsBackWhenCanceledDuringBegin(t *testing.T) {
	tx := &fakeTransaction{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runner := newTransactionRunner(func(context.Context, pgx.TxOptions) (transaction, error) {
		cancel()
		return tx, nil
	})
	runner.rollbackTimeout = 100 * time.Millisecond
	callbackCalls := 0

	err := runner.Within(ctx, func(context.Context) error {
		callbackCalls++
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Within() error = %v, want context cancellation", err)
	}
	if callbackCalls != 0 {
		t.Fatalf("callback calls = %d, want 0", callbackCalls)
	}
	if tx.rollbackCalls != 1 || tx.commitCalls != 0 || !tx.closed {
		t.Fatalf("rollback/commit/closed = %d/%d/%v, want 1/0/true",
			tx.rollbackCalls, tx.commitCalls, tx.closed)
	}
}

func TestTransactionRunnerRollsBackWhenCanceledAfterSuccessfulCallback(t *testing.T) {
	tx := &fakeTransaction{}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := runner.Within(ctx, func(context.Context) error {
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Within() error = %v, want context cancellation", err)
	}
	if beginner.beginCalls != 1 || tx.rollbackCalls != 1 || tx.commitCalls != 0 || !tx.closed {
		t.Fatalf("begin/rollback/commit/closed = %d/%d/%d/%v, want 1/1/0/true",
			beginner.beginCalls, tx.rollbackCalls, tx.commitCalls, tx.closed)
	}
}

func TestTransactionRunnerDoesNotRetryCommitCancellation(t *testing.T) {
	tx := &fakeTransaction{commitErr: context.Canceled}
	beginner := &fakeTransactionBeginner{queued: []*fakeTransaction{tx}}
	runner := newTestTransactionRunner(beginner)
	callbackCalls := 0

	err := runner.Within(context.Background(), func(context.Context) error {
		callbackCalls++
		return nil
	})
	var unknownErr *CommitOutcomeUnknownError
	if !errors.As(err, &unknownErr) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Within() error = %v, want CommitOutcomeUnknownError wrapping cancellation", err)
	}
	if callbackCalls != 1 || beginner.beginCalls != 1 || tx.commitCalls != 1 || tx.rollbackCalls != 0 {
		t.Fatalf("callback/begin/commit/rollback = %d/%d/%d/%d, want 1/1/1/0",
			callbackCalls, beginner.beginCalls, tx.commitCalls, tx.rollbackCalls)
	}
}

func TestTransactionRunnerIdentifiesItsBackingPool(t *testing.T) {
	pool := new(pgxpool.Pool)
	otherPool := new(pgxpool.Pool)
	runner := NewTransactionRunner(pool)

	if !runner.UsesPool(pool) {
		t.Fatal("runner did not recognize its configured pool")
	}
	if runner.UsesPool(otherPool) {
		t.Fatal("runner accepted a different pool instance")
	}
	if runner.UsesPool(nil) {
		t.Fatal("runner accepted a nil pool")
	}

	var nilRunner *TransactionRunner
	if nilRunner.UsesPool(pool) {
		t.Fatal("nil runner reported ownership of a pool")
	}
	if NewTransactionRunner(nil).UsesPool(pool) {
		t.Fatal("runner created without a pool reported a backing pool")
	}
}
