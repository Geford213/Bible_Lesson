package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/platform/eventing"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Use the real least-privilege split: business writes append through the
// bible_runtime transaction, while worker operations run through bible_system.
// Both URLs must point to the same explicitly disposable database.
func TestPostgresEventingIntegration(t *testing.T) {
	runtimeDatabaseURL := os.Getenv("PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL")
	systemDatabaseURL := os.Getenv("PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL")
	if runtimeDatabaseURL == "" || systemDatabaseURL == "" {
		t.Skip("PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL and PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL are required for disposable PostgreSQL eventing tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	runtimePool, err := pgxpool.New(ctx, runtimeDatabaseURL)
	if err != nil {
		t.Fatalf("create runtime integration test pool: %v", err)
	}
	defer runtimePool.Close()
	systemPool, err := pgxpool.New(ctx, systemDatabaseURL)
	if err != nil {
		t.Fatalf("create system integration test pool: %v", err)
	}
	defer systemPool.Close()
	if err := runtimePool.Ping(ctx); err != nil {
		t.Fatalf("ping runtime integration test PostgreSQL: %v", err)
	}
	if err := systemPool.Ping(ctx); err != nil {
		t.Fatalf("ping system integration test PostgreSQL: %v", err)
	}

	var migrationTable bool
	if err := systemPool.QueryRow(ctx, "SELECT to_regclass('public.platform_event_outbox') IS NOT NULL").Scan(&migrationTable); err != nil {
		t.Fatal(err)
	}
	if !migrationTable {
		t.Fatal("migration 000048 is not applied to the disposable test database")
	}

	systemRunner := platformpostgres.NewTransactionRunner(systemPool)
	store, err := NewStoreWithRunner(systemPool, systemRunner)
	if err != nil {
		t.Fatal(err)
	}
	// The producer path must join runtime transactions; consumer processing
	// must create transactions on the trusted system pool.
	runner := platformpostgres.NewTransactionRunner(runtimePool)
	newEvent := func(aggregateID string) eventing.Envelope {
		t.Helper()
		envelope, err := eventing.NewEnvelope(
			"learning.lesson_completed", 1, "learning", "student",
			aggregateID, map[string]any{"student_id": aggregateID, "lesson_id": 7},
		)
		if err != nil {
			t.Fatal(err)
		}
		return envelope
	}
	appendEvent := func(envelope eventing.Envelope, consumers ...string) eventing.Envelope {
		t.Helper()
		var persisted eventing.Envelope
		err := runner.Within(ctx, func(txCtx context.Context) error {
			var appendErr error
			persisted, appendErr = store.Append(txCtx, envelope, consumers)
			return appendErr
		})
		if err != nil {
			t.Fatalf("append event: %v", err)
		}
		return persisted
	}
	// The Platform adapter must never silently open an independent transaction.
	if _, err := store.Append(context.Background(), newEvent("outside-transaction-"+eventingID()), []string{"consumer"}); !errors.Is(err, eventing.ErrNoActiveTransaction) {
		t.Fatalf("Append() outside TransactionRunner error = %v, want ErrNoActiveTransaction", err)
	}

	eventCount := func(eventID string) int {
		t.Helper()
		var count int
		if err := systemPool.QueryRow(ctx,
			"SELECT count(*) FROM public.platform_event_outbox WHERE event_id = $1::uuid",
			eventID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	deliveryStatus := func(eventID, consumer string) string {
		t.Helper()
		var status string
		if err := systemPool.QueryRow(ctx,
			"SELECT status FROM public.platform_event_deliveries WHERE event_id = $1::uuid AND consumer_name = $2",
			eventID, consumer).Scan(&status); err != nil {
			t.Fatal(err)
		}
		return status
	}

	inboxStatus := func(eventID, consumer string) string {
		t.Helper()
		var status string
		if err := systemPool.QueryRow(ctx,
			"SELECT status FROM public.platform_event_inbox WHERE event_id = $1::uuid AND consumer_name = $2",
			eventID, consumer).Scan(&status); err != nil {
			t.Fatal(err)
		}
		return status
	}


	deliveryCount := func(eventID, consumer string) int {
		t.Helper()
		var count int
		if err := systemPool.QueryRow(ctx,
			"SELECT count(*) FROM public.platform_event_deliveries WHERE event_id = $1::uuid AND consumer_name = $2",
			eventID, consumer).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	deliveryAttemptCount := func(eventID, consumer string) int {
		t.Helper()
		var attempts int
		if err := systemPool.QueryRow(ctx,
			"SELECT attempt_count FROM public.platform_event_deliveries WHERE event_id = $1::uuid AND consumer_name = $2",
			eventID, consumer).Scan(&attempts); err != nil {
			t.Fatal(err)
		}
		return attempts
	}
	deliveryLeaseUntil := func(eventID, consumer string) time.Time {
		t.Helper()
		var leaseUntil time.Time
		if err := systemPool.QueryRow(ctx,
			"SELECT lease_until FROM public.platform_event_deliveries WHERE event_id = $1::uuid AND consumer_name = $2",
			eventID, consumer).Scan(&leaseUntil); err != nil {
			t.Fatal(err)
		}
		return leaseUntil
	}
	inboxCount := func(eventID, consumer string) int {
		t.Helper()
		var count int
		if err := systemPool.QueryRow(ctx,
			"SELECT count(*) FROM public.platform_event_inbox WHERE event_id = $1::uuid AND consumer_name = $2",
			eventID, consumer).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}

	// TransactionRunner integration: every multi-statement store operation
	// joins the caller's transaction. Rolling back the caller must undo all
	// intermediate delivery, lease, Inbox, and acknowledgement changes.
	dispatchRollbackEvent := appendEvent(newEvent("dispatch-transaction-"+eventingID()), "dispatch-transaction-consumer")
	dispatchRollback := errors.New("rollback outer dispatch transaction")
	err = systemRunner.Within(ctx, func(txCtx context.Context) error {
		count, dispatchErr := store.Dispatch(txCtx, 1)
		if dispatchErr != nil {
			return dispatchErr
		}
		if count != 1 {
			return fmt.Errorf("Dispatch() created %d rows inside outer transaction, want 1", count)
		}
		return dispatchRollback
	})
	if !errors.Is(err, dispatchRollback) {
		t.Fatalf("Dispatch() did not join outer transaction: %v", err)
	}
	if got := deliveryCount(dispatchRollbackEvent.EventID, "dispatch-transaction-consumer"); got != 0 {
		t.Fatalf("Dispatch() escaped outer rollback: delivery count = %d, want 0", got)
	}
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatalf("dispatch after rollback: %v", err)
	}

	claimRollbackEvent := appendEvent(newEvent("claim-transaction-"+eventingID()), "claim-transaction-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatalf("dispatch claim rollback event: %v", err)
	}
	claimRollback := errors.New("rollback outer claim transaction")
	err = systemRunner.Within(ctx, func(txCtx context.Context) error {
		claimed, claimErr := store.Claim(txCtx, "claim-transaction-consumer", "claim-rollback-worker", 1, time.Minute, 3)
		if claimErr != nil {
			return claimErr
		}
		if len(claimed) != 1 {
			return fmt.Errorf("Claim() returned %d rows inside outer transaction, want 1", len(claimed))
		}
		return claimRollback
	})
	if !errors.Is(err, claimRollback) {
		t.Fatalf("Claim() did not join outer transaction: %v", err)
	}
	if got := deliveryStatus(claimRollbackEvent.EventID, "claim-transaction-consumer"); got != "pending" {
		t.Fatalf("Claim() escaped outer rollback: delivery status = %s, want pending", got)
	}
	if got := deliveryAttemptCount(claimRollbackEvent.EventID, "claim-transaction-consumer"); got != 0 {
		t.Fatalf("Claim() escaped outer rollback: attempt count = %d, want 0", got)
	}
	if got := inboxCount(claimRollbackEvent.EventID, "claim-transaction-consumer"); got != 0 {
		t.Fatalf("Claim() escaped outer rollback: Inbox rows = %d, want 0", got)
	}
	claimedForRenew, err := store.Claim(ctx, "claim-transaction-consumer", "claim-worker", 1, time.Minute, 3)
	if err != nil || len(claimedForRenew) != 1 {
		t.Fatalf("claim after outer rollback = %d, %v", len(claimedForRenew), err)
	}

	leaseBeforeRollback := deliveryLeaseUntil(claimRollbackEvent.EventID, "claim-transaction-consumer")
	renewRollback := errors.New("rollback outer lease renewal transaction")
	err = systemRunner.Within(ctx, func(txCtx context.Context) error {
		renewed, renewErr := store.RenewLease(txCtx, claimedForRenew[0], 2*time.Minute)
		if renewErr != nil {
			return renewErr
		}
		if !renewed {
			return eventing.ErrLeaseLost
		}
		return renewRollback
	})
	if !errors.Is(err, renewRollback) {
		t.Fatalf("RenewLease() did not join outer transaction: %v", err)
	}
	leaseAfterRollback := deliveryLeaseUntil(claimRollbackEvent.EventID, "claim-transaction-consumer")
	if !leaseBeforeRollback.Equal(leaseAfterRollback) {
		t.Fatalf("RenewLease() escaped outer rollback: before=%s after=%s", leaseBeforeRollback, leaseAfterRollback)
	}

	processRollback := errors.New("rollback outer event processing transaction")
	err = systemRunner.Within(ctx, func(txCtx context.Context) error {
		if processErr := store.Process(txCtx, claimedForRenew[0], func(context.Context, eventing.Envelope) error {
			return nil
		}); processErr != nil {
			return processErr
		}
		return processRollback
	})
	if !errors.Is(err, processRollback) {
		t.Fatalf("Process() did not join outer transaction: %v", err)
	}
	if got := deliveryStatus(claimRollbackEvent.EventID, "claim-transaction-consumer"); got != "leased" {
		t.Fatalf("Process() escaped outer rollback: delivery status = %s, want leased", got)
	}
	if got := inboxCount(claimRollbackEvent.EventID, "claim-transaction-consumer"); got != 0 {
		t.Fatalf("Process() escaped outer rollback: Inbox rows = %d, want 0", got)
	}
	if err := store.Process(ctx, claimedForRenew[0], func(context.Context, eventing.Envelope) error {
		return nil
	}); err != nil {
		t.Fatalf("Process() after rollback: %v", err)
	}
	if got := deliveryStatus(claimRollbackEvent.EventID, "claim-transaction-consumer"); got != "delivered" {
		t.Fatalf("Process() after rollback status = %s, want delivered", got)
	}

	failRollbackEvent := appendEvent(newEvent("fail-transaction-"+eventingID()), "fail-transaction-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	failLease, err := store.Claim(ctx, "fail-transaction-consumer", "fail-worker", 1, time.Minute, 1)
	if err != nil || len(failLease) != 1 {
		t.Fatalf("claim fail rollback event = %d, %v", len(failLease), err)
	}
	failRollback := errors.New("rollback outer failure transaction")
	err = systemRunner.Within(ctx, func(txCtx context.Context) error {
		if failErr := store.Fail(txCtx, failLease[0], errors.New("permanent failure"), false,
			eventing.RetryPolicy{MaxAttempts: 1, InitialDelay: time.Millisecond, MaximumDelay: time.Millisecond}); failErr != nil {
			return failErr
		}
		return failRollback
	})
	if !errors.Is(err, failRollback) {
		t.Fatalf("Fail() did not join outer transaction: %v", err)
	}
	if got := deliveryStatus(failRollbackEvent.EventID, "fail-transaction-consumer"); got != "leased" {
		t.Fatalf("Fail() escaped outer rollback: delivery status = %s, want leased", got)
	}
	if got := inboxCount(failRollbackEvent.EventID, "fail-transaction-consumer"); got != 0 {
		t.Fatalf("Fail() escaped outer rollback: Inbox rows = %d, want 0", got)
	}
	if err := store.Fail(ctx, failLease[0], errors.New("permanent failure"), false,
		eventing.RetryPolicy{MaxAttempts: 1, InitialDelay: time.Millisecond, MaximumDelay: time.Millisecond}); err != nil {
		t.Fatalf("Fail() after rollback: %v", err)
	}
	if got := deliveryStatus(failRollbackEvent.EventID, "fail-transaction-consumer"); got != "dead_letter" {
		t.Fatalf("Fail() after rollback status = %s, want dead_letter", got)
	}
	replayRollback := errors.New("rollback outer replay transaction")
	err = systemRunner.Within(ctx, func(txCtx context.Context) error {
		if replayErr := store.Replay(txCtx, failRollbackEvent.EventID, "fail-transaction-consumer"); replayErr != nil {
			return replayErr
		}
		return replayRollback
	})
	if !errors.Is(err, replayRollback) {
		t.Fatalf("Replay() did not join outer transaction: %v", err)
	}
	if got := deliveryStatus(failRollbackEvent.EventID, "fail-transaction-consumer"); got != "dead_letter" {
		t.Fatalf("Replay() escaped outer rollback: delivery status = %s, want dead_letter", got)
	}
	if err := store.Replay(ctx, failRollbackEvent.EventID, "fail-transaction-consumer"); err != nil {
		t.Fatalf("Replay() after rollback: %v", err)
	}
	if got := deliveryStatus(failRollbackEvent.EventID, "fail-transaction-consumer"); got != "pending" {
		t.Fatalf("Replay() after rollback status = %s, want pending", got)
	}

	// 1-3: append joins the active transaction; rollback removes both the
	// sequence increment and outbox row, while commit preserves the envelope.
	rolledBack := newEvent("rollback-" + eventingID())
	marker := errors.New("force source transaction rollback")
	err = runner.Within(ctx, func(txCtx context.Context) error {
		if _, appendErr := store.Append(txCtx, rolledBack, []string{"rollback-consumer"}); appendErr != nil {
			return appendErr
		}
		return marker
	})
	if err == nil || eventCount(rolledBack.EventID) != 0 {
		t.Fatalf("rollback did not remove the outbox event: err=%v rows=%d", err, eventCount(rolledBack.EventID))
	}
	committed := appendEvent(newEvent("independent-"+eventingID()), "consumer-a", "consumer-b")
	if committed.SequenceNumber != 1 || eventCount(committed.EventID) != 1 {
		t.Fatalf("committed outbox event missing or sequence invalid: %+v", committed)
	}

	// 4-6: each consumer gets its own delivery and Inbox key. A failed
	// consumer does not alter the acknowledgement state of its sibling.
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatalf("dispatch committed event: %v", err)
	}
	consumerA, err := store.Claim(ctx, "consumer-a", "worker-a", 10, time.Minute, 3)
	if err != nil || len(consumerA) != 1 {
		t.Fatalf("claim consumer-a = %d, %v", len(consumerA), err)
	}
	consumerB, err := store.Claim(ctx, "consumer-b", "worker-b", 10, time.Minute, 3)
	if err != nil || len(consumerB) != 1 {
		t.Fatalf("claim consumer-b = %d, %v", len(consumerB), err)
	}
	handlerCalls := 0
	if err := store.Process(ctx, consumerA[0], func(context.Context, eventing.Envelope) error {
		handlerCalls++
		return nil
	}); err != nil {
		t.Fatalf("process consumer-a: %v", err)
	}
	// Redelivery of an already processed Inbox event is acknowledged without
	// applying the consumer's business operation for a second time.
	if err := store.Process(ctx, consumerA[0], func(context.Context, eventing.Envelope) error {
		handlerCalls++
		return nil
	}); err != nil {
		t.Fatalf("deduplicate consumer-a: %v", err)
	}
	if handlerCalls != 1 {
		t.Fatalf("Inbox deduplication invoked handler %d times", handlerCalls)
	}
	failure := errors.New("consumer-b simulated failure")
	if err := store.Process(ctx, consumerB[0], func(context.Context, eventing.Envelope) error {
		return failure
	}); err == nil {
		t.Fatal("consumer-b failure was not returned")
	}
	if err := store.Fail(ctx, consumerB[0], failure, false, eventing.RetryPolicy{
		MaxAttempts: 1, InitialDelay: time.Millisecond, MaximumDelay: time.Millisecond,
	}); err != nil {
		t.Fatalf("record consumer-b failure: %v", err)
	}
	if got := deliveryStatus(committed.EventID, "consumer-a"); got != "delivered" {
		t.Fatalf("consumer-a status = %s, want delivered", got)
	}
	if got := deliveryStatus(committed.EventID, "consumer-b"); got != "dead_letter" {
		t.Fatalf("consumer-b status = %s, want dead_letter", got)
	}
	if err := store.Replay(ctx, committed.EventID, "consumer-b"); err != nil {
		t.Fatalf("replay consumer-b dead letter: %v", err)
	}
	replayed, err := store.Claim(ctx, "consumer-b", "worker-b-restarted", 1, time.Minute, 3)
	if err != nil || len(replayed) != 1 {
		t.Fatalf("claim replayed consumer-b = %d, %v", len(replayed), err)
	}
	if err := store.Process(ctx, replayed[0], func(context.Context, eventing.Envelope) error { return nil }); err != nil {
		t.Fatalf("process replayed consumer-b: %v", err)
	}

	// 7-8: retry gets a finite backoff and the attempt limit transitions to
	// dead-letter. Failure metadata is recorded in the Inbox independently.
	retryEvent := appendEvent(newEvent("retry-"+eventingID()), "retry-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	firstAttempt, err := store.Claim(ctx, "retry-consumer", "retry-worker", 1, time.Minute, 2)
	if err != nil || len(firstAttempt) != 1 {
		t.Fatalf("claim retry attempt one = %d, %v", len(firstAttempt), err)
	}
	retryFailure := errors.New("temporary database dependency failure")
	if err := store.Process(ctx, firstAttempt[0], func(context.Context, eventing.Envelope) error { return retryFailure }); err == nil {
		t.Fatal("temporary handler failure was not returned")
	}
	retryPolicy := eventing.RetryPolicy{MaxAttempts: 2, InitialDelay: 10 * time.Millisecond, MaximumDelay: 20 * time.Millisecond}
	if err := store.Fail(ctx, firstAttempt[0], retryFailure, false, retryPolicy); err != nil {
		t.Fatal(err)
	}
	if got := deliveryStatus(retryEvent.EventID, "retry-consumer"); got != "retry" {
		t.Fatalf("retry status = %s, want retry", got)
	}
	time.Sleep(15 * time.Millisecond)
	secondAttempt, err := store.Claim(ctx, "retry-consumer", "retry-worker", 1, time.Minute, 2)
	if err != nil || len(secondAttempt) != 1 || secondAttempt[0].Attempt != 2 {
		t.Fatalf("claim retry attempt two = %+v, %v", secondAttempt, err)
	}
	if err := store.Fail(ctx, secondAttempt[0], retryFailure, false, retryPolicy); err != nil {
		t.Fatal(err)
	}
	if got := deliveryStatus(retryEvent.EventID, "retry-consumer"); got != "dead_letter" {
		t.Fatalf("retry limit status = %s, want dead_letter", got)
	}

	// 9-10, 18: a lease is fenced by its token and can be reclaimed after
	// expiration by a newly constructed store (process restart simulation).
	_ = appendEvent(newEvent("recovery-"+eventingID()), "recovery-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	expiredLease, err := store.Claim(ctx, "recovery-consumer", "worker-before-restart", 1, 50*time.Millisecond, 3)
	if err != nil || len(expiredLease) != 1 {
		t.Fatalf("claim expiring lease = %d, %v", len(expiredLease), err)
	}
	time.Sleep(70 * time.Millisecond)
	restartedStore, err := NewStoreWithRunner(systemPool, platformpostgres.NewTransactionRunner(systemPool))
	if err != nil {
		t.Fatal(err)
	}
	reclaimed, err := restartedStore.Claim(ctx, "recovery-consumer", "worker-after-restart", 1, time.Minute, 3)
	if err != nil || len(reclaimed) != 1 {
		t.Fatalf("reclaim expired lease = %d, %v", len(reclaimed), err)
	}
	if reclaimed[0].LeaseToken == expiredLease[0].LeaseToken || reclaimed[0].Attempt != 2 {
		t.Fatalf("reclaimed lease did not receive a new fence/attempt: before=%+v after=%+v", expiredLease[0], reclaimed[0])
	}
	if ok, err := store.RenewLease(ctx, expiredLease[0], time.Minute); err != nil || ok {
		t.Fatalf("stale worker renewed a reclaimed lease: ok=%v err=%v", ok, err)
	}
	if err := store.Fail(ctx, expiredLease[0], errors.New("stale worker failure"), false, eventing.DefaultRetryPolicy()); !errors.Is(err, eventing.ErrLeaseLost) {
		t.Fatalf("stale worker changed a reclaimed delivery: %v", err)
	}

	// An expired lease at the finite attempt limit must become a dead letter,
	// and the worker restart must leave durable failure metadata in the Inbox.
	_ = appendEvent(newEvent("expired-limit-"+eventingID()), "expired-limit-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	lastAttempt, err := store.Claim(ctx, "expired-limit-consumer", "worker-last-attempt", 1, 50*time.Millisecond, 1)
	if err != nil || len(lastAttempt) != 1 || lastAttempt[0].Attempt != 1 {
		t.Fatalf("claim final lease = %+v, %v", lastAttempt, err)
	}
	time.Sleep(70 * time.Millisecond)
	afterExpiry, err := store.Claim(ctx, "expired-limit-consumer", "worker-after-expiry", 1, time.Minute, 1)
	if err != nil || len(afterExpiry) != 0 {
		t.Fatalf("claim after max-attempt lease expiry = %+v, %v", afterExpiry, err)
	}
	if got := deliveryStatus(lastAttempt[0].Event.EventID, "expired-limit-consumer"); got != "dead_letter" {
		t.Fatalf("expired max-attempt delivery status = %s, want dead_letter", got)
	}
	if got := inboxStatus(lastAttempt[0].Event.EventID, "expired-limit-consumer"); got != "failed" {
		t.Fatalf("expired max-attempt Inbox status = %s, want failed", got)
	}

	// 11-12: ordering is per aggregate and consumer, not global. A later
	// sequence cannot be claimed until the earlier sequence is acknowledged.
	orderingAggregate := "ordered-" + eventingID()
	var ordered []eventing.Envelope
	if err := runner.Within(ctx, func(txCtx context.Context) error {
		for i := 0; i < 2; i++ {
			envelope := newEvent(orderingAggregate)
			persisted, appendErr := store.Append(txCtx, envelope, []string{"ordered-consumer"})
			if appendErr != nil {
				return appendErr
			}
			ordered = append(ordered, persisted)
		}
		return nil
	}); err != nil {
		t.Fatalf("append ordered events: %v", err)
	}
	if ordered[0].SequenceNumber != 1 || ordered[1].SequenceNumber != 2 {
		t.Fatalf("aggregate sequence = %d,%d", ordered[0].SequenceNumber, ordered[1].SequenceNumber)
	}
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	firstOrdered, err := store.Claim(ctx, "ordered-consumer", "ordered-worker", 10, time.Minute, 3)
	if err != nil || len(firstOrdered) != 1 || firstOrdered[0].Event.SequenceNumber != 1 {
		t.Fatalf("first ordered claim = %+v, %v", firstOrdered, err)
	}
	if err := store.Process(ctx, firstOrdered[0], func(context.Context, eventing.Envelope) error { return nil }); err != nil {
		t.Fatal(err)
	}
	secondOrdered, err := store.Claim(ctx, "ordered-consumer", "ordered-worker", 10, time.Minute, 3)
	if err != nil || len(secondOrdered) != 1 || secondOrdered[0].Event.SequenceNumber != 2 {
		t.Fatalf("second ordered claim = %+v, %v", secondOrdered, err)
	}

	// 13: concurrent workers use SKIP LOCKED and never receive the same
	// active delivery lease.
	var concurrentEvents []eventing.Envelope
	if err := runner.Within(ctx, func(txCtx context.Context) error {
		for i := 0; i < 8; i++ {
			envelope := newEvent(fmt.Sprintf("parallel-%s-%d", eventingID(), i))
			persisted, appendErr := store.Append(txCtx, envelope, []string{"parallel-consumer"})
			if appendErr != nil {
				return appendErr
			}
			concurrentEvents = append(concurrentEvents, persisted)
		}
		return nil
	}); err != nil {
		t.Fatalf("append parallel events: %v", err)
	}
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var resultMu sync.Mutex
	claimedIDs := make(map[string]bool)
	errs := make(chan error, 2)
	for _, workerID := range []string{"parallel-worker-a", "parallel-worker-b"} {
		wg.Add(1)
		go func(workerID string) {
			defer wg.Done()
			items, claimErr := store.Claim(ctx, "parallel-consumer", workerID, 8, time.Minute, 3)
			if claimErr != nil {
				errs <- claimErr
				return
			}
			resultMu.Lock()
			defer resultMu.Unlock()
			for _, item := range items {
				if claimedIDs[item.Event.EventID] {
					errs <- fmt.Errorf("event %s was leased twice", item.Event.EventID)
				}
				claimedIDs[item.Event.EventID] = true
			}
		}(workerID)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if len(claimedIDs) != len(concurrentEvents) {
		t.Fatalf("concurrent workers claimed %d of %d independent deliveries", len(claimedIDs), len(concurrentEvents))
	}

	// The disposable test database retains its rows until the CI container is removed.
}

func eventingID() string {
	// IDs are used only as collision-resistant test labels. Event IDs themselves
	// are generated by eventing.NewEnvelope using crypto/rand UUIDs.
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
