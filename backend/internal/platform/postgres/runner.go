package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultTransactionMaxRetries = 2
	defaultTransactionRetryDelay = 20 * time.Millisecond
	maxTransactionRetryDelay     = 100 * time.Millisecond
	defaultRollbackTimeout       = 5 * time.Second
)

var (
	// ErrNilTransactionContext indicates that Within was called without a context.
	ErrNilTransactionContext = errors.New("PostgreSQL transaction context is nil")
	// ErrNilTransactionCallback indicates that Within was called without a callback.
	ErrNilTransactionCallback = errors.New("PostgreSQL transaction callback is nil")
	// ErrTransactionRunnerUnavailable indicates that the runner has no configured pool.
	ErrTransactionRunnerUnavailable = errors.New("PostgreSQL transaction runner has no connection pool")
)

// BeginError identifies a failure to start a transaction.
type BeginError struct {
	Err error
}

func (e *BeginError) Error() string {
	return fmt.Sprintf("begin PostgreSQL transaction: %v", e.Err)
}

func (e *BeginError) Unwrap() error { return e.Err }

// CallbackError identifies a callback failure after its transaction was rolled back.
type CallbackError struct {
	Err error
}

func (e *CallbackError) Error() string {
	return fmt.Sprintf("PostgreSQL transaction callback failed: %v", e.Err)
}

func (e *CallbackError) Unwrap() error { return e.Err }

// RollbackError identifies a callback failure for which rollback also failed.
// Both causes are exposed to errors.Is and errors.As.
type RollbackError struct {
	CallbackErr error
	RollbackErr error
}

func (e *RollbackError) Error() string {
	return fmt.Sprintf(
		"rollback PostgreSQL transaction after callback failure (%v): %v",
		e.CallbackErr,
		e.RollbackErr,
	)
}

func (e *RollbackError) Unwrap() []error {
	return []error{e.CallbackErr, e.RollbackErr}
}

// CommitOutcomeUnknownError means Commit returned an error and the caller
// cannot safely determine whether PostgreSQL committed the transaction.
// It must not be retried automatically.
type CommitOutcomeUnknownError struct {
	Err error
}

func (e *CommitOutcomeUnknownError) Error() string {
	return fmt.Sprintf("PostgreSQL transaction commit outcome is unknown: %v", e.Err)
}

func (e *CommitOutcomeUnknownError) Unwrap() error { return e.Err }

// transaction is deliberately smaller than pgx.Tx. The transaction itself is
// kept inside Platform and is never exposed through Module APIs.
type transaction interface {
	Executor
	Commit(context.Context) error
	Rollback(context.Context) error
}

type transactionBeginFunc func(context.Context, pgx.TxOptions) (transaction, error)

// TransactionRunner owns transactions started from its configured pool.
// Callbacks may be retried, so they must contain only database operations that
// participate in this transaction; do not perform external API calls,
// notifications, or other non-transactional side effects inside a callback.
type TransactionRunner struct {
	pool            *pgxpool.Pool
	begin           transactionBeginFunc
	maxRetries      int
	retryDelay      time.Duration
	maxRetryDelay   time.Duration
	rollbackTimeout time.Duration
}

// NewTransactionRunner creates a transaction runner backed by pool. A nil pool
// produces an unavailable runner whose Within method returns a typed sentinel
// error rather than panicking.
func NewTransactionRunner(pool *pgxpool.Pool) *TransactionRunner {
	runner := newTransactionRunner(nil)
	if pool == nil {
		return runner
	}

	runner.pool = pool
	runner.begin = func(ctx context.Context, options pgx.TxOptions) (transaction, error) {
		return pool.BeginTx(ctx, options)
	}
	return runner
}

// UsesPool reports whether this runner begins transactions from the exact
// pool instance supplied by the caller. It allows adapters to reject accidental
// cross-pool injection while keeping pgx.Tx and the Begin callback private.
func (r *TransactionRunner) UsesPool(pool *pgxpool.Pool) bool {
	return r != nil && pool != nil && r.pool == pool
}

func newTransactionRunner(begin transactionBeginFunc) *TransactionRunner {
	return &TransactionRunner{
		begin:           begin,
		maxRetries:      defaultTransactionMaxRetries,
		retryDelay:      defaultTransactionRetryDelay,
		maxRetryDelay:   maxTransactionRetryDelay,
		rollbackTimeout: defaultRollbackTimeout,
	}
}

// Within executes work in one READ COMMITTED transaction. If ctx already
// carries a Platform or legacy Student transaction, work joins it and the
// existing owner remains solely responsible for Commit and Rollback.
//
// The callback can be executed more than once after a deadlock or serialization
// failure, and therefore must not perform external side effects.
func (r *TransactionRunner) Within(ctx context.Context, work func(context.Context) error) error {
	if ctx == nil {
		return ErrNilTransactionContext
	}
	if work == nil {
		return ErrNilTransactionCallback
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if _, ok := ExecutorFromContext(ctx); ok {
		return work(ctx)
	}
	if r == nil || r.begin == nil {
		return ErrTransactionRunnerUnavailable
	}

	for retry := 0; ; retry++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		err := r.withinOnce(ctx, work)
		if !r.shouldRetry(err, retry) {
			return err
		}

		if err := waitForTransactionRetry(ctx, r.retryDelayFor(retry)); err != nil {
			return fmt.Errorf("wait before retrying PostgreSQL transaction: %w", err)
		}
	}
}

func (r *TransactionRunner) withinOnce(ctx context.Context, work func(context.Context) error) error {
	tx, err := r.begin(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return &BeginError{Err: err}
	}
	if tx == nil {
		return &BeginError{Err: errors.New("pool returned a nil transaction without an error")}
	}

	finished := false
	defer func() {
		recovered := recover()
		if !finished {
			// A request may already be canceled. Rollback gets a bounded cleanup
			// context detached from cancellation, while preserving context values.
			_ = r.rollback(ctx, tx)
			finished = true
		}
		if recovered != nil {
			panic(recovered)
		}
	}()

	// Begin may complete concurrently with request cancellation. Do not invoke
	// application work after cancellation; release the acquired transaction.
	if contextErr := ctx.Err(); contextErr != nil {
		finished = true
		if rollbackErr := r.rollback(ctx, tx); rollbackErr != nil {
			return errors.Join(contextErr, fmt.Errorf("rollback PostgreSQL transaction after begin cancellation: %w", rollbackErr))
		}
		return contextErr
	}

	transactionCtx := context.WithValue(ctx, transactionContextKey{}, transactionContext{
		executor: limitExecutor(tx),
	})

	if callbackErr := work(transactionCtx); callbackErr != nil {
		finished = true
		if rollbackErr := r.rollback(ctx, tx); rollbackErr != nil {
			return &RollbackError{
				CallbackErr: callbackErr,
				RollbackErr: rollbackErr,
			}
		}
		return &CallbackError{Err: callbackErr}
	}

	if contextErr := ctx.Err(); contextErr != nil {
		finished = true
		if rollbackErr := r.rollback(ctx, tx); rollbackErr != nil {
			return &RollbackError{
				CallbackErr: contextErr,
				RollbackErr: rollbackErr,
			}
		}
		return &CallbackError{Err: contextErr}
	}

	if commitErr := tx.Commit(ctx); commitErr != nil {
		// Commit may have reached PostgreSQL even when the client received an
		// error. Do not issue a retry or claim that the operation was undone.
		finished = true
		return &CommitOutcomeUnknownError{Err: commitErr}
	}

	finished = true
	return nil
}

func (r *TransactionRunner) rollback(ctx context.Context, tx transaction) error {
	timeout := defaultRollbackTimeout
	if r != nil && r.rollbackTimeout > 0 {
		timeout = r.rollbackTimeout
	}

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	return tx.Rollback(cleanupCtx)
}

func (r *TransactionRunner) shouldRetry(err error, retriesAlreadyUsed int) bool {
	if r == nil || retriesAlreadyUsed >= r.maxRetries {
		return false
	}

	var callbackErr *CallbackError
	if !errors.As(err, &callbackErr) {
		// Begin, rollback, and commit failures are never retried.
		return false
	}

	var postgresErr *pgconn.PgError
	if !errors.As(callbackErr.Err, &postgresErr) {
		return false
	}

	return postgresErr.Code == "40P01" || postgresErr.Code == "40001"
}

func (r *TransactionRunner) retryDelayFor(retry int) time.Duration {
	delay := r.retryDelay
	maxDelay := r.maxRetryDelay
	if maxDelay <= 0 {
		maxDelay = maxTransactionRetryDelay
	}
	if delay <= 0 {
		return 0
	}

	for i := 0; i < retry && delay < maxDelay; i++ {
		if delay > maxDelay/2 {
			return maxDelay
		}
		delay *= 2
	}
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

func waitForTransactionRetry(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
