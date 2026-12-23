package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const maxActiveTelegraphJobs = 2

type TelegraphQueue struct {
	pool *pgxpool.Pool
}

var _ ports.TelegraphQueue = (*TelegraphQueue)(nil)

// NewTelegraphQueue creates a PostgreSQL-backed lease queue.
func NewTelegraphQueue(pool *pgxpool.Pool) *TelegraphQueue {
	return &TelegraphQueue{pool: pool}
}

// Enqueue is idempotent. It reopens completed work when a newly published lesson
// references a chapter, but never changes queued work or resets an active lease.
func (q *TelegraphQueue) Enqueue(ctx context.Context, reference domain.ChapterReference) error {
	if q == nil || q.pool == nil {
		return fmt.Errorf("Scripture PostgreSQL Telegraph queue is not configured")
	}
	if err := reference.Validate(); err != nil {
		return err
	}
	_, err := q.pool.Exec(ctx, `
		INSERT INTO bible_chapter_telegraph_jobs (translation_code, book_id, chapter_number)
		VALUES ($1, $2, $3)
		ON CONFLICT (translation_code, book_id, chapter_number) DO UPDATE
		SET status = 'queued',
		    attempts = 0,
		    available_at = now(),
		    lease_until = NULL,
		    lease_token = NULL,
		    last_error = NULL,
		    completed_at = NULL,
		    updated_at = now()
		WHERE bible_chapter_telegraph_jobs.status = 'completed'
	`, reference.TranslationCode.String(), int(reference.BookID), reference.ChapterNumber)
	if err != nil {
		return mapDatabaseError("enqueue Telegraph chapter", err)
	}
	return nil
}


// EnqueueIfMissing adds a backfill candidate only when no queue row exists.
// Unlike Enqueue, it never reopens a completed item.
func (q *TelegraphQueue) EnqueueIfMissing(ctx context.Context, reference domain.ChapterReference) error {
	if q == nil || q.pool == nil {
		return fmt.Errorf("Scripture PostgreSQL Telegraph queue is not configured")
	}
	if err := reference.Validate(); err != nil {
		return err
	}
	_, err := q.pool.Exec(ctx, `
		INSERT INTO bible_chapter_telegraph_jobs (translation_code, book_id, chapter_number)
		VALUES ($1, $2, $3)
		ON CONFLICT (translation_code, book_id, chapter_number) DO NOTHING
	`, reference.TranslationCode.String(), int(reference.BookID), reference.ChapterNumber)
	if err != nil {
		return mapDatabaseError("backfill Telegraph chapter job", err)
	}
	return nil
}

// Claim leases one available job in a short transaction. A global advisory lock
// protects the active-job count across all backend instances.
func (q *TelegraphQueue) Claim(ctx context.Context, leaseDuration time.Duration) (domain.TelegraphPreparationJob, error) {
	if q == nil || q.pool == nil || leaseDuration <= 0 {
		return domain.TelegraphPreparationJob{}, fmt.Errorf("%w: invalid Telegraph queue or lease duration", domain.ErrTelegraphLeaseConflict)
	}
	leaseMilliseconds := leaseDuration.Milliseconds()
	if leaseMilliseconds < 1 {
		leaseMilliseconds = 1
	}
	var tokenBytes [16]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return domain.TelegraphPreparationJob{}, fmt.Errorf("generate Telegraph lease token: %w", err)
	}
	leaseToken := hex.EncodeToString(tokenBytes[:])

	tx, err := q.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.TelegraphPreparationJob{}, fmt.Errorf("begin Telegraph queue claim: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	const globalClaimLock = "bible_chapter_telegraph_jobs:global_concurrency"
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", globalClaimLock); err != nil {
		return domain.TelegraphPreparationJob{}, fmt.Errorf("lock Telegraph queue claims: %w", err)
	}

	var activeJobs int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)::INTEGER
		FROM bible_chapter_telegraph_jobs
		WHERE status = 'processing' AND lease_until > now()
	`).Scan(&activeJobs); err != nil {
		return domain.TelegraphPreparationJob{}, fmt.Errorf("count active Telegraph jobs: %w", err)
	}
	if activeJobs >= maxActiveTelegraphJobs {
		if err := tx.Commit(ctx); err != nil {
			return domain.TelegraphPreparationJob{}, fmt.Errorf("commit Telegraph concurrency check: %w", err)
		}
		return domain.TelegraphPreparationJob{}, domain.ErrNoPendingTelegraphJobs
	}

	var job domain.TelegraphPreparationJob
	var bookID, chapterNumber int16
	err = tx.QueryRow(ctx, `
		UPDATE bible_chapter_telegraph_jobs AS job
		SET status = 'processing',
		    attempts = job.attempts + 1,
		    lease_until = now() + ($1::double precision * INTERVAL '1 millisecond'),
		    lease_token = $2,
		    updated_at = now()
		WHERE job.id = (
		    SELECT candidate.id
		    FROM bible_chapter_telegraph_jobs AS candidate
		    WHERE (
		        (candidate.status = 'queued' AND candidate.available_at <= now())
		        OR
		        (candidate.status = 'processing' AND candidate.lease_until <= now())
		    )
		    ORDER BY candidate.available_at, candidate.id
		    LIMIT 1
		    FOR UPDATE SKIP LOCKED
		)
		RETURNING job.id, job.translation_code, job.book_id, job.chapter_number,
		          job.attempts, job.lease_token
	`, leaseMilliseconds, leaseToken).Scan(
		&job.ID,
		&job.Reference.TranslationCode,
		&bookID,
		&chapterNumber,
		&job.Attempts,
		&job.LeaseToken,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return domain.TelegraphPreparationJob{}, fmt.Errorf("commit empty Telegraph queue claim: %w", commitErr)
			}
			return domain.TelegraphPreparationJob{}, domain.ErrNoPendingTelegraphJobs
		}
		return domain.TelegraphPreparationJob{}, mapDatabaseError("claim Telegraph chapter job", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.TelegraphPreparationJob{}, fmt.Errorf("commit Telegraph job lease: %w", err)
	}
	job.Reference.BookID = domain.BookID(bookID)
	job.Reference.ChapterNumber = int(chapterNumber)
	if err := job.Validate(); err != nil {
		return domain.TelegraphPreparationJob{}, err
	}
	return job, nil
}

// Complete acknowledges a job only when the caller still owns its lease token.
func (q *TelegraphQueue) Complete(ctx context.Context, job domain.TelegraphPreparationJob) error {
	if q == nil || q.pool == nil {
		return fmt.Errorf("Scripture PostgreSQL Telegraph queue is not configured")
	}
	if err := job.Validate(); err != nil {
		return err
	}
	tag, err := q.pool.Exec(ctx, `
		UPDATE bible_chapter_telegraph_jobs
		SET status = 'completed',
		    lease_until = NULL,
		    lease_token = NULL,
		    last_error = NULL,
		    completed_at = now(),
		    updated_at = now()
		WHERE id = $1 AND status = 'processing' AND lease_token = $2
	`, job.ID, job.LeaseToken)
	if err != nil {
		return mapDatabaseError("complete Telegraph chapter job", err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrTelegraphLeaseConflict
	}
	return nil
}

// Retry releases the current lease and schedules another attempt with a bounded
// error message. Only the owner of the current lease may reschedule the job.
func (q *TelegraphQueue) Retry(
	ctx context.Context,
	job domain.TelegraphPreparationJob,
	delay time.Duration,
	cause error,
) error {
	if q == nil || q.pool == nil {
		return fmt.Errorf("Scripture PostgreSQL Telegraph queue is not configured")
	}
	if err := job.Validate(); err != nil {
		return err
	}
	if delay < 0 {
		return fmt.Errorf("%w: retry delay cannot be negative", domain.ErrTelegraphLeaseConflict)
	}
	lastError := "unknown error"
	if cause != nil {
		lastError = strings.TrimSpace(cause.Error())
	}
	if runes := []rune(lastError); len(runes) > 1000 {
		lastError = string(runes[:1000])
	}
	tag, err := q.pool.Exec(ctx, `
		UPDATE bible_chapter_telegraph_jobs
		SET status = 'queued',
		    available_at = now() + ($3::double precision * INTERVAL '1 millisecond'),
		    lease_until = NULL,
		    lease_token = NULL,
		    last_error = $4,
		    completed_at = NULL,
		    updated_at = now()
		WHERE id = $1 AND status = 'processing' AND lease_token = $2
	`, job.ID, job.LeaseToken, delay.Milliseconds(), lastError)
	if err != nil {
		return mapDatabaseError("retry Telegraph chapter job", err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrTelegraphLeaseConflict
	}
	return nil
}
