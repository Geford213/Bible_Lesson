package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const cleanupTimeout = 5 * time.Second

func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), cleanupTimeout)
}

func (r *Runner) acquireAdvisoryLock(ctx context.Context) (err error) {
	// If pgx or an unexpected runtime path panics while a lock request is in
	// flight, the server may already have granted the session lock. Closing the
	// dedicated connection is the only unambiguous recovery in that case.
	defer func() {
		if panicValue := recover(); panicValue != nil {
			r.closeAfterUncertainLock()
			panic(panicValue)
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: %w", ErrAdvisoryLockAcquisition, err)
		}
		var acquired bool
		if err := r.conn.QueryRow(ctx, `SELECT pg_catalog.pg_try_advisory_lock($1)`, r.cfg.AdvisoryLockKey).Scan(&acquired); err != nil {
			// The server may have granted the lock even if the response was lost.
			// Closing this dedicated session is the only safe way to guarantee
			// that no ambiguous session-level lock survives.
			r.closeAfterUncertainLock()
			return fmt.Errorf("%w: %w", ErrAdvisoryLockAcquisition, err)
		}
		if acquired {
			return nil
		}

		timer := time.NewTimer(r.cfg.LockPollInterval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return fmt.Errorf("%w: %w", ErrAdvisoryLockAcquisition, ctx.Err())
		case <-timer.C:
		}
	}
}

func (r *Runner) releaseAdvisoryLock() error {
	if r.closed || r.conn == nil || r.conn.IsClosed() {
		r.closed = true
		return nil
	}
	ctx, cancel := cleanupContext()
	var unlocked bool
	err := r.conn.QueryRow(ctx, `SELECT pg_catalog.pg_advisory_unlock($1)`, r.cfg.AdvisoryLockKey).Scan(&unlocked)
	cancel()
	if err == nil && unlocked {
		return nil
	}
	if err == nil {
		err = errors.New("PostgreSQL reported that the session did not own the migration lock")
	}
	// Use a fresh bounded context: the unlock request may have exhausted its
	// deadline, but closing the dedicated session must still be attempted.
	closeCtx, closeCancel := cleanupContext()
	defer closeCancel()
	closeErr := r.closeConnection(closeCtx)
	if closeErr != nil {
		return errors.Join(fmt.Errorf("unlock migration advisory lock: %w", err), closeErr)
	}
	return fmt.Errorf("unlock migration advisory lock; dedicated session was closed: %w", err)
}

func (r *Runner) closeAfterUncertainLock() {
	ctx, cancel := cleanupContext()
	defer cancel()
	_ = r.closeConnection(ctx)
}

func (r *Runner) closeConnection(ctx context.Context) error {
	if r.closed || r.conn == nil || r.conn.IsClosed() {
		r.closed = true
		return nil
	}
	err := r.conn.Close(ctx)
	r.closed = true
	if err != nil {
		return fmt.Errorf("close dedicated migration session: %w", err)
	}
	return nil
}
