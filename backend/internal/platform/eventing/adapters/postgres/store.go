package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/platform/eventing"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const maxStoredErrorBytes = 2048

var (
	consumerNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	uuidPattern         = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

// Store is the PostgreSQL adapter for the Platform Eventing contracts. Its
// pool must use the trusted bible_system role for dispatch, claims, Inbox, and
// delivery state. Append deliberately uses only ExecutorFromContext, so source
// events still join the caller's bible_runtime business transaction.
type Store struct {
	pool   *pgxpool.Pool
	runner *platformpostgres.TransactionRunner
}

// NewStore creates a store backed by the trusted bible_system pool.
func NewStore(pool *pgxpool.Pool) (*Store, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: PostgreSQL pool is nil", eventing.ErrInvalidConfiguration)
	}
	return NewStoreWithRunner(pool, platformpostgres.NewTransactionRunner(pool))
}

// NewStoreWithRunner allows the Composition Root to supply its shared
// TransactionRunner. The runner must be backed by this exact trusted bible_system
// pool so every Store operation uses the same connection role and transaction owner.
func NewStoreWithRunner(pool *pgxpool.Pool, runner *platformpostgres.TransactionRunner) (*Store, error) {
	if pool == nil || runner == nil || !runner.UsesPool(pool) {
		return nil, fmt.Errorf("%w: Store requires a TransactionRunner backed by the supplied bible_system pool", eventing.ErrInvalidConfiguration)
	}
	return &Store{pool: pool, runner: runner}, nil
}

func (s *Store) withTransaction(
	ctx context.Context,
	work func(context.Context, platformpostgres.Executor) error,
) error {
	if ctx == nil {
		return eventing.ErrNilContext
	}
	if s == nil || s.pool == nil || s.runner == nil || work == nil {
		return fmt.Errorf("%w: PostgreSQL event store or transaction callback is unavailable", eventing.ErrInvalidConfiguration)
	}

	err := s.runner.Within(ctx, func(txCtx context.Context) error {
		executor, ok := platformpostgres.ExecutorFromContext(txCtx)
		if !ok {
			return eventing.ErrNoActiveTransaction
		}
		return work(txCtx, executor)
	})
	return markRetryablePostgresError(err)
}

// Append persists the event and its consumer target snapshot using the active
// transaction executor. It returns ErrNoActiveTransaction rather than writing
// outside the business transaction.
func (s *Store) Append(ctx context.Context, envelope eventing.Envelope, consumers []string) (eventing.Envelope, error) {
	if ctx == nil {
		return eventing.Envelope{}, eventing.ErrNilContext
	}
	if s == nil {
		return eventing.Envelope{}, fmt.Errorf("%w: PostgreSQL event store is nil", eventing.ErrInvalidConfiguration)
	}
	executor, ok := platformpostgres.ExecutorFromContext(ctx)
	if !ok {
		return eventing.Envelope{}, eventing.ErrNoActiveTransaction
	}
	if err := envelope.Validate(); err != nil {
		return eventing.Envelope{}, err
	}
	if len(consumers) == 0 {
		return eventing.Envelope{}, eventing.ErrNoConsumers
	}
	consumerNames := make([]string, 0, len(consumers))
	seen := make(map[string]struct{}, len(consumers))
	for _, name := range consumers {
		if name != strings.TrimSpace(name) || !validConsumerName(name) {
			return eventing.Envelope{}, fmt.Errorf("%w: consumer name must be a canonical lowercase identifier", eventing.ErrInvalidConfiguration)
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		consumerNames = append(consumerNames, name)
	}
	if len(consumerNames) == 0 {
		return eventing.Envelope{}, eventing.ErrNoConsumers
	}
	sort.Strings(consumerNames)

	// The aggregate counter is locked and incremented in the same transaction
	// as the source business write and outbox insert. Rollback reuses the number.
	err := executor.QueryRow(ctx, `
		INSERT INTO public.platform_event_aggregate_sequences (
			aggregate_type, aggregate_id, last_sequence
		)
		VALUES ($1, $2, 1)
		ON CONFLICT (aggregate_type, aggregate_id)
		DO UPDATE SET last_sequence = public.platform_event_aggregate_sequences.last_sequence + 1
		RETURNING last_sequence
	`, envelope.AggregateType, envelope.AggregateID).Scan(&envelope.SequenceNumber)
	if err != nil {
		return eventing.Envelope{}, fmt.Errorf("allocate aggregate event sequence: %w", err)
	}

	encoded, err := json.Marshal(envelope)
	if err != nil {
		return eventing.Envelope{}, fmt.Errorf("encode event envelope: %w", err)
	}
	_, err = executor.Exec(ctx, `
		INSERT INTO public.platform_event_outbox (
			event_id, event_type, event_version, producer, aggregate_type,
			aggregate_id, sequence_number, occurred_at, envelope
		)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)
	`,
		envelope.EventID, envelope.EventType, envelope.EventVersion, envelope.Producer,
		envelope.AggregateType, envelope.AggregateID, envelope.SequenceNumber,
		envelope.OccurredAt, string(encoded),
	)
	if err != nil {
		return eventing.Envelope{}, fmt.Errorf("insert platform event outbox row: %w", err)
	}

	_, err = executor.Exec(ctx, `
		INSERT INTO public.platform_event_outbox_targets (event_id, consumer_name)
		SELECT $1::uuid, target.consumer_name
		FROM unnest($2::text[]) AS target(consumer_name)
	`, envelope.EventID, consumerNames)
	if err != nil {
		return eventing.Envelope{}, fmt.Errorf("insert platform event consumer targets: %w", err)
	}
	return envelope, nil
}

// Dispatch materializes missing deliveries from the immutable target snapshot.
// ON CONFLICT makes the operation safe with multiple dispatcher processes.

func (s *Store) Dispatch(ctx context.Context, limit int) (int64, error) {
	if ctx == nil {
		return 0, eventing.ErrNilContext
	}
	if limit <= 0 {
		return 0, fmt.Errorf("%w: invalid dispatcher batch size", eventing.ErrInvalidConfiguration)
	}

	var dispatched int64
	err := s.withTransaction(ctx, func(txCtx context.Context, executor platformpostgres.Executor) error {
		dispatched = 0
		tag, err := executor.Exec(txCtx, `
			WITH candidates AS (
				SELECT target.event_id, target.consumer_name
				FROM public.platform_event_outbox_targets AS target
				LEFT JOIN public.platform_event_deliveries AS delivery
				  ON delivery.event_id = target.event_id
				 AND delivery.consumer_name = target.consumer_name
				JOIN public.platform_event_outbox AS event
				  ON event.event_id = target.event_id
				WHERE delivery.event_id IS NULL
				ORDER BY event.occurred_at, event.aggregate_type, event.aggregate_id,
				         event.sequence_number, target.consumer_name
				LIMIT $1
			)
			INSERT INTO public.platform_event_deliveries (event_id, consumer_name)
			SELECT event_id, consumer_name
			FROM candidates
			ON CONFLICT (event_id, consumer_name) DO NOTHING
		`, limit)
		if err != nil {
			return fmt.Errorf("dispatch platform event targets: %w", err)
		}
		dispatched = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, err
	}
	return dispatched, nil
}

// Claim obtains independent leases for one consumer. Expired attempts at the
// finite retry limit become dead letters; all other expired leases are safely
// reclaimable after a process restart.

func (s *Store) Claim(
	ctx context.Context,
	consumerName string,
	workerID string,
	limit int,
	leaseDuration time.Duration,
	maxAttempts int,
) ([]eventing.Delivery, error) {
	if ctx == nil {
		return nil, eventing.ErrNilContext
	}
	if !validConsumerName(consumerName) || !validWorkerID(workerID) ||
		limit <= 0 || leaseDuration.Milliseconds() < 1 || maxAttempts <= 0 {
		return nil, fmt.Errorf("%w: invalid claim arguments", eventing.ErrInvalidConfiguration)
	}

	deliveries := make([]eventing.Delivery, 0)
	err := s.withTransaction(ctx, func(txCtx context.Context, executor platformpostgres.Executor) error {
		// TransactionRunner may retry the callback after a deadlock or
		// serialization failure. Never leak results from an aborted attempt.
		deliveries = deliveries[:0]

		// Keep lock order consistent with Process, Fail, and Replay:
		// Inbox first, Delivery second. This entire recovery+claim sequence is
		// committed or rolled back as one transaction.
		_, err := executor.Exec(txCtx, `
			INSERT INTO public.platform_event_inbox (
				consumer_name, event_id, status, attempt_count, last_error
			)
			SELECT
				delivery.consumer_name,
				delivery.event_id,
				'failed',
				delivery.attempt_count,
				jsonb_build_object(
					'reason', 'lease_expired_at_attempt_limit',
					'attempt_count', delivery.attempt_count,
					'failed_at', clock_timestamp()
				)
			FROM public.platform_event_deliveries AS delivery
			WHERE delivery.consumer_name = $1
			  AND delivery.status = 'leased'
			  AND delivery.lease_until <= clock_timestamp()
			  AND delivery.attempt_count >= $2
			ON CONFLICT (consumer_name, event_id) DO UPDATE
			SET status = 'failed',
			    attempt_count = GREATEST(public.platform_event_inbox.attempt_count, EXCLUDED.attempt_count),
			    processed_at = NULL,
			    last_error = EXCLUDED.last_error
			WHERE public.platform_event_inbox.status <> 'processed'
		`, consumerName, maxAttempts)
		if err != nil {
			return fmt.Errorf("record Inbox failures for expired platform event leases: %w", err)
		}

		_, err = executor.Exec(txCtx, `
			UPDATE public.platform_event_deliveries
			SET status = 'dead_letter',
			    lease_owner = NULL,
			    lease_token = NULL,
			    lease_until = NULL,
			    last_error = jsonb_build_object(
			        'reason', 'lease_expired_at_attempt_limit',
			        'attempt_count', attempt_count,
			        'failed_at', clock_timestamp()
			    ),
			    updated_at = clock_timestamp()
			WHERE consumer_name = $1
			  AND status = 'leased'
			  AND lease_until <= clock_timestamp()
			  AND attempt_count >= $2
		`, consumerName, maxAttempts)
		if err != nil {
			return fmt.Errorf("dead-letter expired platform event leases: %w", err)
		}

		rows, err := executor.Query(txCtx, `
			WITH candidates AS (
				SELECT delivery.event_id, delivery.consumer_name
				FROM public.platform_event_deliveries AS delivery
				JOIN public.platform_event_outbox AS event
				  ON event.event_id = delivery.event_id
				WHERE delivery.consumer_name = $1
				  AND delivery.attempt_count < $5
				  AND (
				      (delivery.status IN ('pending', 'retry')
				       AND delivery.available_at <= clock_timestamp())
				      OR
				      (delivery.status = 'leased'
				       AND delivery.lease_until <= clock_timestamp())
				  )
				  -- Do not overtake any earlier event targeted to this consumer,
				  -- including a target that the dispatcher has not materialized yet.
				  AND NOT EXISTS (
				      SELECT 1
				      FROM public.platform_event_outbox AS earlier_event
				      JOIN public.platform_event_outbox_targets AS earlier_target
				        ON earlier_target.event_id = earlier_event.event_id
				       AND earlier_target.consumer_name = delivery.consumer_name
				      LEFT JOIN public.platform_event_deliveries AS earlier_delivery
				        ON earlier_delivery.event_id = earlier_target.event_id
				       AND earlier_delivery.consumer_name = earlier_target.consumer_name
				      WHERE earlier_event.aggregate_type = event.aggregate_type
				        AND earlier_event.aggregate_id = event.aggregate_id
				        AND earlier_event.sequence_number < event.sequence_number
				        AND COALESCE(earlier_delivery.status, 'pending') <> 'delivered'
				  )
				ORDER BY event.aggregate_type, event.aggregate_id,
				         event.sequence_number, event.occurred_at
				LIMIT $3
				FOR UPDATE OF delivery SKIP LOCKED
			),
			claimed AS (
				UPDATE public.platform_event_deliveries AS delivery
				SET status = 'leased',
				    attempt_count = delivery.attempt_count + 1,
				    lease_owner = $2,
				    lease_token = gen_random_uuid(),
				    lease_until = clock_timestamp() + ($4::bigint * interval '1 millisecond'),
				    updated_at = clock_timestamp()
				FROM candidates
				WHERE delivery.event_id = candidates.event_id
				  AND delivery.consumer_name = candidates.consumer_name
				RETURNING delivery.event_id, delivery.consumer_name,
				          delivery.attempt_count, delivery.lease_owner,
				          delivery.lease_token, delivery.lease_until
			)
			SELECT claimed.event_id::text, claimed.consumer_name,
			       claimed.attempt_count, claimed.lease_owner,
			       claimed.lease_token::text, claimed.lease_until,
			       event.envelope::text
			FROM claimed
			JOIN public.platform_event_outbox AS event
			  ON event.event_id = claimed.event_id
			ORDER BY event.aggregate_type, event.aggregate_id, event.sequence_number
		`, consumerName, workerID, limit, leaseDuration.Milliseconds(), maxAttempts)
		if err != nil {
			return fmt.Errorf("claim platform event deliveries: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var delivery eventing.Delivery
			var envelopeJSON string
			if err := rows.Scan(
				&delivery.Event.EventID,
				&delivery.ConsumerName,
				&delivery.Attempt,
				&delivery.WorkerID,
				&delivery.LeaseToken,
				&delivery.LeaseUntil,
				&envelopeJSON,
			); err != nil {
				return fmt.Errorf("scan claimed platform event: %w", err)
			}
			if err := json.Unmarshal([]byte(envelopeJSON), &delivery.Event); err != nil {
				return fmt.Errorf("decode claimed event envelope %s: %w", delivery.Event.EventID, err)
			}
			if err := delivery.Event.Validate(); err != nil {
				return fmt.Errorf("validate claimed event envelope: %w", err)
			}
			delivery.WorkerID = workerID
			deliveries = append(deliveries, delivery)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read claimed platform events: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return deliveries, nil
}

// RenewLease extends a lease only while its current token is still active.
// A stale worker cannot renew a lease that another process has reclaimed.

func (s *Store) RenewLease(ctx context.Context, delivery eventing.Delivery, leaseDuration time.Duration) (bool, error) {
	if ctx == nil {
		return false, eventing.ErrNilContext
	}
	if leaseDuration.Milliseconds() < 1 {
		return false, fmt.Errorf("%w: lease duration must be at least one millisecond", eventing.ErrInvalidConfiguration)
	}
	if err := validateLeaseDelivery(delivery); err != nil {
		return false, err
	}

	renewed := false
	err := s.withTransaction(ctx, func(txCtx context.Context, executor platformpostgres.Executor) error {
		renewed = false
		var leaseUntil time.Time
		err := executor.QueryRow(txCtx, `
			UPDATE public.platform_event_deliveries
			SET lease_until = clock_timestamp() + ($5::bigint * interval '1 millisecond'),
			    updated_at = clock_timestamp()
			WHERE event_id = $1::uuid
			  AND consumer_name = $2
			  AND status = 'leased'
			  AND lease_owner = $3
			  AND lease_token = $4::uuid
			  AND lease_until > clock_timestamp()
			RETURNING lease_until
		`,
			delivery.Event.EventID, delivery.ConsumerName, delivery.WorkerID,
			delivery.LeaseToken, leaseDuration.Milliseconds(),
		).Scan(&leaseUntil)
		if errors.Is(err, pgx.ErrNoRows) {
			renewed = false
			return nil
		}
		if err != nil {
			return fmt.Errorf("renew platform event lease: %w", err)
		}
		renewed = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return renewed, nil
}

// Process runs handler database writes, marks Inbox processed, and acknowledges
// this consumer's delivery in one TransactionRunner transaction. A duplicate
// processed Inbox event is acknowledged without invoking handler again.
func (s *Store) Process(ctx context.Context, delivery eventing.Delivery, handler eventing.Handler) error {
	if ctx == nil {
		return eventing.ErrNilContext
	}
	if s == nil || s.runner == nil || handler == nil {
		return fmt.Errorf("%w: invalid event processing arguments", eventing.ErrInvalidConfiguration)
	}
	if err := validateLeaseDelivery(delivery); err != nil {
		return err
	}

	return s.withTransaction(ctx, func(txCtx context.Context, executor platformpostgres.Executor) error {
		var insertedEventID string
		err := executor.QueryRow(txCtx, `
			INSERT INTO public.platform_event_inbox (
				consumer_name, event_id, status, attempt_count
			)
			VALUES ($1, $2::uuid, 'processing', $3)
			ON CONFLICT (consumer_name, event_id) DO UPDATE
			SET status = 'processing',
			    attempt_count = GREATEST(
			        public.platform_event_inbox.attempt_count + 1,
			        EXCLUDED.attempt_count
			    ),
			    processed_at = NULL,
			    last_error = NULL
			WHERE public.platform_event_inbox.status <> 'processed'
			RETURNING event_id::text
		`, delivery.ConsumerName, delivery.Event.EventID, delivery.Attempt).Scan(&insertedEventID)
		if errors.Is(err, pgx.ErrNoRows) {
			// A prior committed attempt already applied this consumer's change.
			// Delivery acknowledgement is idempotent for the delivered state.
			return acknowledge(executor, txCtx, delivery)
		}
		if err != nil {
			return fmt.Errorf("begin platform event Inbox attempt: %w", err)
		}

		if err := handler(txCtx, delivery.Event); err != nil {
			return err
		}
		tag, err := executor.Exec(txCtx, `
			UPDATE public.platform_event_inbox
			SET status = 'processed',
			    processed_at = clock_timestamp(),
			    last_error = NULL
			WHERE consumer_name = $1
			  AND event_id = $2::uuid
			  AND status = 'processing'
		`, delivery.ConsumerName, delivery.Event.EventID)
		if err != nil {
			return fmt.Errorf("mark platform event Inbox processed: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("platform event Inbox row disappeared during processing")
		}
		return acknowledge(executor, txCtx, delivery)
	})
}

func acknowledge(executor platformpostgres.Executor, ctx context.Context, delivery eventing.Delivery) error {
	tag, err := executor.Exec(ctx, `
		UPDATE public.platform_event_deliveries
		SET status = 'delivered',
		    delivered_at = clock_timestamp(),
		    lease_owner = NULL,
		    lease_token = NULL,
		    lease_until = NULL,
		    last_error = NULL,
		    updated_at = clock_timestamp()
		WHERE event_id = $1::uuid
		  AND consumer_name = $2
		  AND status = 'leased'
		  AND lease_owner = $3
		  AND lease_token = $4::uuid
		  AND lease_until > clock_timestamp()
	`, delivery.Event.EventID, delivery.ConsumerName, delivery.WorkerID, delivery.LeaseToken)
	if err != nil {
		return fmt.Errorf("acknowledge platform event delivery: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var status string
	err = executor.QueryRow(ctx, `
		SELECT status
		FROM public.platform_event_deliveries
		WHERE event_id = $1::uuid AND consumer_name = $2
	`, delivery.Event.EventID, delivery.ConsumerName).Scan(&status)
	if err == nil && status == "delivered" {
		return nil
	}
	return eventing.ErrLeaseLost
}

// Fail records the attempt error and independently schedules retry or dead
// letter for this consumer. The lease token fences stale workers from updating
// a delivery that has already been reclaimed.
func (s *Store) Fail(
	ctx context.Context,
	delivery eventing.Delivery,
	cause error,
	permanent bool,
	policy eventing.RetryPolicy,
) error {
	if ctx == nil {
		return eventing.ErrNilContext
	}
	if s == nil || s.runner == nil {
		return fmt.Errorf("%w: PostgreSQL event store is unavailable", eventing.ErrInvalidConfiguration)
	}
	if err := validateLeaseDelivery(delivery); err != nil {
		return err
	}
	if cause == nil {
		cause = errors.New("consumer failed without an error")
	}
	policy = policy.Normalize()
	attempt := delivery.Attempt
	if attempt < 1 {
		attempt = 1
	}
	message := cause.Error()
	if len(message) > maxStoredErrorBytes {
		message = message[:maxStoredErrorBytes]
	}
	errorJSON, err := json.Marshal(map[string]any{
		"message":   message,
		"type":      fmt.Sprintf("%T", cause),
		"permanent": permanent,
		"failed_at": time.Now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("encode platform event failure metadata: %w", err)
	}
	delay := policy.Delay(attempt)

	return s.withTransaction(ctx, func(txCtx context.Context, executor platformpostgres.Executor) error {
		inboxTag, err := executor.Exec(txCtx, `
			INSERT INTO public.platform_event_inbox (
				consumer_name, event_id, status, attempt_count, last_error
			)
			VALUES ($1, $2::uuid, 'failed', $3, $4::jsonb)
			ON CONFLICT (consumer_name, event_id) DO UPDATE
			SET status = 'failed',
			    attempt_count = GREATEST(
			        public.platform_event_inbox.attempt_count,
			        EXCLUDED.attempt_count
			    ),
			    processed_at = NULL,
			    last_error = EXCLUDED.last_error
			WHERE public.platform_event_inbox.status <> 'processed'
		`, delivery.ConsumerName, delivery.Event.EventID, attempt, string(errorJSON))
		if err != nil {
			return fmt.Errorf("record platform event Inbox failure: %w", err)
		}
		if inboxTag.RowsAffected() != 1 {
			return eventing.ErrLeaseLost
		}

		var status string
		err = executor.QueryRow(txCtx, `
			UPDATE public.platform_event_deliveries
			SET status = CASE
			        WHEN $5::boolean OR attempt_count >= $6::integer THEN 'dead_letter'
			        ELSE 'retry'
			    END,
			    available_at = CASE
			        WHEN $5::boolean OR attempt_count >= $6::integer
			        THEN available_at
			        ELSE clock_timestamp() + ($7::bigint * interval '1 millisecond')
			    END,
			    lease_owner = NULL,
			    lease_token = NULL,
			    lease_until = NULL,
			    last_error = $8::jsonb,
			    updated_at = clock_timestamp()
			WHERE event_id = $1::uuid
			  AND consumer_name = $2
			  AND status = 'leased'
			  AND lease_owner = $3
			  AND lease_token = $4::uuid
			  AND lease_until > clock_timestamp()
			RETURNING status
		`,
			delivery.Event.EventID, delivery.ConsumerName, delivery.WorkerID, delivery.LeaseToken,
			permanent, policy.MaxAttempts, delay.Milliseconds(), string(errorJSON),
		).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return eventing.ErrLeaseLost
		}
		if err != nil {
			return fmt.Errorf("record platform event delivery failure: %w", err)
		}
		return nil
	})
}

// Replay returns one dead-lettered consumer delivery to pending. It does not
// affect the event or any other consumer's state.
func (s *Store) Replay(ctx context.Context, eventID, consumerName string) error {
	if ctx == nil {
		return eventing.ErrNilContext
	}
	if s == nil || s.runner == nil {
		return fmt.Errorf("%w: PostgreSQL event store is unavailable", eventing.ErrInvalidConfiguration)
	}
	if !uuidPattern.MatchString(eventID) || !validConsumerName(consumerName) {
		return fmt.Errorf("%w: invalid event ID or consumer name", eventing.ErrInvalidConfiguration)
	}
	return s.withTransaction(ctx, func(txCtx context.Context, executor platformpostgres.Executor) error {
		inboxTag, err := executor.Exec(txCtx, `
			UPDATE public.platform_event_inbox
			SET status = 'failed',
			    attempt_count = 0,
			    processed_at = NULL,
			    last_error = NULL
			WHERE event_id = $1::uuid
			  AND consumer_name = $2
			  AND status <> 'processed'
		`, eventID, consumerName)
		if err != nil {
			return fmt.Errorf("reset Inbox metadata for replay: %w", err)
		}
		if inboxTag.RowsAffected() != 1 {
			return eventing.ErrNoReplayableDelivery
		}

		tag, err := executor.Exec(txCtx, `
			UPDATE public.platform_event_deliveries
			SET status = 'pending',
			    attempt_count = 0,
			    available_at = clock_timestamp(),
			    lease_owner = NULL,
			    lease_token = NULL,
			    lease_until = NULL,
			    delivered_at = NULL,
			    last_error = NULL,
			    updated_at = clock_timestamp()
			WHERE event_id = $1::uuid
			  AND consumer_name = $2
			  AND status = 'dead_letter'
		`, eventID, consumerName)
		if err != nil {
			return fmt.Errorf("replay dead-lettered platform event: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return eventing.ErrNoReplayableDelivery
		}
		return nil
	})
}

func validConsumerName(name string) bool {
	return consumerNamePattern.MatchString(name)
}

func validWorkerID(workerID string) bool {
	return workerID != "" && workerID == strings.TrimSpace(workerID) &&
		len(workerID) <= 128 && !strings.ContainsRune(workerID, 0)
}

func validateLeaseDelivery(delivery eventing.Delivery) error {
	if !validConsumerName(delivery.ConsumerName) || !validWorkerID(delivery.WorkerID) ||
		!uuidPattern.MatchString(delivery.LeaseToken) {
		return eventing.ErrInvalidLease
	}
	if err := delivery.Event.Validate(); err != nil {
		return err
	}
	if delivery.Event.SequenceNumber <= 0 {
		return fmt.Errorf("%w: persisted event has no aggregate sequence", eventing.ErrInvalidEnvelope)
	}
	return nil
}


// retryablePostgresError marks connection-level and retryable transaction failures
// without making the eventing contract depend on pgx/PostgreSQL error types.
type retryablePostgresError struct {
	err error
}

func (e *retryablePostgresError) Error() string   { return e.err.Error() }
func (e *retryablePostgresError) Unwrap() error   { return e.err }
func (e *retryablePostgresError) Retryable() bool { return true }

func markRetryablePostgresError(err error) error {
	if err == nil || eventing.IsRetryableStoreError(err) || !isRetryablePostgresError(err) {
		return err
	}
	return &retryablePostgresError{err: err}
}

func isRetryablePostgresError(err error) bool {
	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) {
		switch {
		case strings.HasPrefix(postgresErr.Code, "08"),
			postgresErr.Code == "40001", // serialization_failure
			postgresErr.Code == "40P01", // deadlock_detected
			postgresErr.Code == "53300", // too_many_connections
			postgresErr.Code == "57P01", // admin_shutdown / terminated backend
			postgresErr.Code == "57P02", // crash_shutdown
			postgresErr.Code == "57P03": // cannot_connect_now
			return true
		}
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		return true
	}
	return errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ETIMEDOUT)
}
