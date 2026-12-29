package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Tele_arch/db/migrate/catalog"
	"github.com/jackc/pgx/v5"
)

// Up applies every pending migration in ascending numeric version order. The
// session advisory lock is acquired before inspecting history and retained
// until all migrations finish, including panic and cancellation cleanup.
func (r *Runner) Up(ctx context.Context, migrations []catalog.Migration) (err error) {
	if ctx == nil {
		return fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.checkOpen(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ordered, err := validateMigrations(migrations)
	if err != nil {
		return err
	}
	return r.withAdvisoryLock(ctx, func() error {
		if err := r.ensureHistoryTable(ctx); err != nil {
			return err
		}
		applied, err := r.readHistory(ctx)
		if err != nil {
			return err
		}
		if err := catalog.ValidateHistory(ordered, applied); err != nil {
			return err
		}
		statuses, err := catalog.CalculateStatus(ordered, applied)
		if err != nil {
			return err
		}

		for _, status := range statuses {
			if status.Applied {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			migration := status.Migration
			if err := r.applyMigration(ctx, migration); err != nil {
				return fmt.Errorf("%w: version %d (%s): %w", ErrMigrationExecution, migration.Version, migration.Filename, err)
			}
		}
		return nil
	})
}

// withAdvisoryLock scopes a session-level lock around one operation. The
// cleanup is independent of the operation context and runs before a panic is
// rethrown, allowing panic-release behavior to be tested directly.
func (r *Runner) withAdvisoryLock(ctx context.Context, operation func() error) (err error) {
	if err := r.acquireAdvisoryLock(ctx); err != nil {
		return err
	}
	defer func() {
		panicValue := recover()
		cleanupErr := r.releaseAdvisoryLock()
		if cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
		if panicValue != nil {
			panic(panicValue)
		}
	}()
	return operation()
}

func (r *Runner) applyMigration(ctx context.Context, migration catalog.Migration) (err error) {
	tx, err := r.conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			cleanupCtx, cancel := cleanupContext()
			defer cancel()
			_ = tx.Rollback(cleanupCtx)
		}
	}()

	startedAt := time.Now()
	if _, err := tx.Exec(ctx, migration.SQL, pgx.QueryExecModeSimpleProtocol); err != nil {
		rollbackErr := rollbackTransaction(tx)
		committed = true // rollbackTransaction has already attempted cleanup.
		return errors.Join(fmt.Errorf("execute SQL: %w", err), rollbackErr)
	}

	// Migrations may use an approved SET LOCAL ROLE for DDL ownership. Restore
	// the authenticated migration role before writing to its history table.
	if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
		rollbackErr := rollbackTransaction(tx)
		committed = true
		return errors.Join(fmt.Errorf("restore migration role before history write: %w", err), rollbackErr)
	}

	duration := time.Since(startedAt)
	if duration < 0 {
		duration = 0
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO public.tele_arch_schema_migrations
		    (version, name, checksum, execution_duration_ns)
		VALUES ($1, $2, $3, $4)
	`, migration.Version, migration.Name, migration.Checksum, int64(duration)); err != nil {
		rollbackErr := rollbackTransaction(tx)
		committed = true
		return errors.Join(fmt.Errorf("insert history record: %w", err), rollbackErr)
	}
	if err := tx.Commit(ctx); err != nil {
		rollbackErr := rollbackTransaction(tx)
		committed = true
		return errors.Join(fmt.Errorf("commit migration transaction: %w", err), rollbackErr)
	}
	committed = true
	return nil
}

func rollbackTransaction(tx pgx.Tx) error {
	cleanupCtx, cancel := cleanupContext()
	defer cancel()
	if err := tx.Rollback(cleanupCtx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		return fmt.Errorf("rollback migration transaction: %w", err)
	}
	return nil
}

// Status is read-only. In particular, it does not create the history table.
// Catalog owns validation and status calculation for both existing and missing
// history, keeping one authoritative implementation of these rules.
func (r *Runner) Status(ctx context.Context, migrations []catalog.Migration) ([]catalog.MigrationStatus, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.checkOpen(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ordered, err := validateMigrations(migrations)
	if err != nil {
		return nil, err
	}
	info, err := r.inspectHistoryTable(ctx)
	if err != nil {
		return nil, err
	}
	if !info.exists {
		return catalog.CalculateStatus(ordered, nil)
	}
	if err := r.validateHistoryTable(ctx, info); err != nil {
		return nil, err
	}
	applied, err := r.readHistory(ctx)
	if err != nil {
		return nil, err
	}
	return catalog.CalculateStatus(ordered, applied)
}

// Version reports the highest applied migration version without creating or
// changing the history table.
func (r *Runner) Version(ctx context.Context) (version int64, found bool, err error) {
	if ctx == nil {
		return 0, false, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.checkOpen(); err != nil {
		return 0, false, err
	}
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	info, err := r.inspectHistoryTable(ctx)
	if err != nil {
		return 0, false, err
	}
	if !info.exists {
		return 0, false, nil
	}
	if err := r.validateHistoryTable(ctx, info); err != nil {
		return 0, false, err
	}
	if err := r.conn.QueryRow(ctx, `
		SELECT COALESCE(MAX(version), 0), COUNT(*) > 0
		FROM public.tele_arch_schema_migrations
	`).Scan(&version, &found); err != nil {
		return 0, false, fmt.Errorf("read current migration version: %w", err)
	}
	return version, found, nil
}
