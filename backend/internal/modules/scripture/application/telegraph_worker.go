package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
)

const (
	telegraphJobLeaseDuration = 2 * time.Minute
	telegraphJobTimeout       = 60 * time.Second
	telegraphWorkerPollDelay  = time.Second
	telegraphBackfillInterval = 5 * time.Minute
	telegraphRetryBaseDelay   = 5 * time.Second
	telegraphRetryMaxDelay    = 30 * time.Minute
)

// TelegraphWorker prepares durable chapter pages outside user-facing request handling.
// PostgreSQL leases coordinate multiple backend instances and cap global concurrency.
type TelegraphWorker struct {
	queue       ports.TelegraphQueue
	publisher   ports.TelegraphPublisher
	reader      ports.PublishedChapterReader
	logger      *slog.Logger
	concurrency int
}

// NewTelegraphWorker creates the background worker. The database adapter enforces
// a global maximum of two active publication jobs even when multiple instances run.
func NewTelegraphWorker(
	queue ports.TelegraphQueue,
	publisher ports.TelegraphPublisher,
	reader ports.PublishedChapterReader,
	logger *slog.Logger,
	concurrency int,
) *TelegraphWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > 4 {
		concurrency = 4
	}
	return &TelegraphWorker{
		queue: queue, publisher: publisher, reader: reader,
		logger: logger, concurrency: concurrency,
	}
}

// Run starts one optional backfill loop and a bounded set of job processors.
func (w *TelegraphWorker) Run(ctx context.Context) error {
	if ctx == nil {
		return errors.New("Telegraph worker context is nil")
	}
	if w == nil || w.queue == nil || w.publisher == nil {
		return errors.New("Telegraph worker queue or publisher is not configured")
	}

	var workers sync.WaitGroup
	if w.reader != nil {
		w.enqueuePublished(ctx)
		workers.Add(1)
		go func() {
			defer workers.Done()
			w.backfillLoop(ctx)
		}()
	}

	w.logger.Info("Scripture Telegraph worker started",
		"worker_count", w.concurrency,
		"lease_seconds", int(telegraphJobLeaseDuration.Seconds()),
		"job_timeout_seconds", int(telegraphJobTimeout.Seconds()),
	)
	for range w.concurrency {
		workers.Add(1)
		go func() {
			defer workers.Done()
			w.runWorker(ctx)
		}()
	}
	<-ctx.Done()
	workers.Wait()
	return nil
}

func (w *TelegraphWorker) backfillLoop(ctx context.Context) {
	ticker := time.NewTicker(telegraphBackfillInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.enqueuePublished(ctx)
		}
	}
}

// enqueuePublished uses EnqueueIfMissing so periodic backfill never reopens a
// completed job. New publications use the separate Enqueue operation.
func (w *TelegraphWorker) enqueuePublished(ctx context.Context) {
	readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	references, err := w.reader.ListPublishedChapterReferences(readCtx)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			w.logger.Warn("could not read published Scripture references for Telegraph backfill", "error", err)
		}
		return
	}
	for _, reference := range references {
		if ctx.Err() != nil {
			return
		}
		if err := reference.Validate(); err != nil {
			w.logger.Warn("skipping invalid published Scripture reference", "error", err)
			continue
		}
		enqueueCtx, enqueueCancel := context.WithTimeout(ctx, 5*time.Second)
		err := w.queue.EnqueueIfMissing(enqueueCtx, reference)
		enqueueCancel()
		if err != nil && ctx.Err() == nil {
			w.logger.Warn("could not enqueue published Scripture reference",
				"book_id", reference.BookID,
				"chapter", reference.ChapterNumber,
				"error", err,
			)
		}
	}
}

func (w *TelegraphWorker) runWorker(ctx context.Context) {
	for ctx.Err() == nil {
		job, err := w.queue.Claim(ctx, telegraphJobLeaseDuration)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if !errors.Is(err, domain.ErrNoPendingTelegraphJobs) {
				w.logger.Warn("could not claim Scripture Telegraph job", "error", err)
				if !waitForTelegraphWorker(ctx, 3*time.Second) {
					return
				}
				continue
			}
			if !waitForTelegraphWorker(ctx, telegraphWorkerPollDelay) {
				return
			}
			continue
		}
		w.processJob(ctx, job)
	}
}

func (w *TelegraphWorker) processJob(ctx context.Context, job domain.TelegraphPreparationJob) {
	if err := job.Validate(); err != nil {
		w.logger.Error("claimed Scripture Telegraph job is invalid", "job_id", job.ID, "error", err)
		return
	}
	jobCtx, cancel := context.WithTimeout(ctx, telegraphJobTimeout)
	pageURL, publishErr := w.publisher.PublishChapter(jobCtx, job.Reference)
	cancel()
	if publishErr == nil && !domain.IsTelegraphPageURL(pageURL) {
		publishErr = domain.ErrInvalidTelegraphLink
	}

	if ctx.Err() != nil {
		// Leave the lease to expire. Another instance can reclaim the job safely.
		return
	}
	if publishErr != nil {
		delay := TelegraphRetryDelay(job.Attempts)
		retryCtx, retryCancel := context.WithTimeout(context.Background(), 5*time.Second)
		retryErr := w.queue.Retry(retryCtx, job, delay, publishErr)
		retryCancel()
		if retryErr != nil {
			w.logger.Error("could not reschedule failed Scripture Telegraph job",
				"job_id", job.ID, "book_id", job.Reference.BookID,
				"chapter", job.Reference.ChapterNumber,
				"publish_error", publishErr, "queue_error", retryErr,
			)
			return
		}
		w.logger.Warn("Scripture Telegraph publication failed; retry scheduled",
			"job_id", job.ID, "book_id", job.Reference.BookID,
			"chapter", job.Reference.ChapterNumber,
			"attempt", job.Attempts, "retry_after_seconds", int(delay.Seconds()),
			"error", publishErr,
		)
		return
	}

	completeCtx, completeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	completeErr := w.queue.Complete(completeCtx, job)
	completeCancel()
	if completeErr != nil {
		w.logger.Error("could not acknowledge completed Scripture Telegraph job",
			"job_id", job.ID, "book_id", job.Reference.BookID,
			"chapter", job.Reference.ChapterNumber, "error", completeErr,
		)
		return
	}
	w.logger.Info("Scripture Telegraph page is ready",
		"job_id", job.ID, "book_id", job.Reference.BookID,
		"chapter", job.Reference.ChapterNumber, "attempt", job.Attempts,
	)
}

// TelegraphRetryDelay returns a capped exponential delay based on the attempt count.
func TelegraphRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := telegraphRetryBaseDelay
	for current := 1; current < attempt && delay < telegraphRetryMaxDelay; current++ {
		if delay > telegraphRetryMaxDelay/2 {
			return telegraphRetryMaxDelay
		}
		delay *= 2
	}
	if delay > telegraphRetryMaxDelay {
		return telegraphRetryMaxDelay
	}
	return delay
}

func waitForTelegraphWorker(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

var _ = fmt.Sprintf
