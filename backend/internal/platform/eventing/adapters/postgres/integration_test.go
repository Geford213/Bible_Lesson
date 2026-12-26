package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/platform/eventing"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Use the real least-privilege split: business writes append through the
// bible_runtime transaction, while worker operations run through bible_system.
// Both URLs must point to the same explicitly disposable database.
func TestPostgresEventingIntegration(t *testing.T) {
	runtimeDatabaseURL := os.Getenv("PLATFORM_EVENTING_RUNTIME_TEST_DATABASE_URL")
	systemDatabaseURL := os.Getenv("PLATFORM_EVENTING_SYSTEM_TEST_DATABASE_URL")
	integrationRequired := os.Getenv("PLATFORM_EVENTING_INTEGRATION_REQUIRED")
	if integrationRequired != "" && integrationRequired != "1" {
		t.Fatalf("PLATFORM_EVENTING_INTEGRATION_REQUIRED must be empty or 1, got %q", integrationRequired)
	}
	if runtimeDatabaseURL == "" || systemDatabaseURL == "" {
		if integrationRequired == "1" {
			t.Fatal("required PostgreSQL eventing integration test has missing runtime/system database URLs")
		}
		t.Skip("disposable PostgreSQL eventing URLs are not configured outside the mandatory integration job")
	}
	if runtimeDatabaseURL == systemDatabaseURL {
		t.Fatal("runtime and system integration tests must use separate role-specific connection URLs")
	}
	validateEventingIntegrationURL(t, runtimeDatabaseURL, "bible_runtime")
	validateEventingIntegrationURL(t, systemDatabaseURL, "bible_system")

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	runtimePool, err := newEventingIntegrationPool(ctx, runtimeDatabaseURL)
	if err != nil {
		t.Fatalf("create runtime integration test pool: %v", err)
	}
	defer runtimePool.Close()
	systemPool, err := newEventingIntegrationPool(ctx, systemDatabaseURL)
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

	runtimeIdentity := readEventingDatabaseIdentity(t, ctx, runtimePool)
	systemIdentity := readEventingDatabaseIdentity(t, ctx, systemPool)
	if runtimeIdentity.CurrentUser != "bible_runtime" || systemIdentity.CurrentUser != "bible_system" {
		t.Fatalf("integration pools are not using the required real roles: runtime=%q system=%q",
			runtimeIdentity.CurrentUser, systemIdentity.CurrentUser)
	}
	if runtimeIdentity.Database != "bible_platform_eventing_test" ||
		systemIdentity.Database != runtimeIdentity.Database ||
		systemIdentity.DatabaseOID != runtimeIdentity.DatabaseOID ||
		systemIdentity.ServerAddress != runtimeIdentity.ServerAddress ||
		systemIdentity.ServerPort != runtimeIdentity.ServerPort ||
		!systemIdentity.PostmasterStart.Equal(runtimeIdentity.PostmasterStart) {
		t.Fatalf("runtime/system URLs do not point to the same disposable PostgreSQL database: runtime=%+v system=%+v",
			runtimeIdentity, systemIdentity)
	}
	assertEventingRolesAndPrivileges(t, ctx, runtimePool, systemPool)

	var readyTables int
	if err := systemPool.QueryRow(ctx, `
		SELECT count(*)
		FROM unnest(ARRAY[
			'platform_event_aggregate_sequences',
			'platform_event_outbox',
			'platform_event_outbox_targets',
			'platform_event_deliveries',
			'platform_event_inbox'
		]) AS required(table_name)
		WHERE to_regclass('public.' || required.table_name) IS NOT NULL
	`).Scan(&readyTables); err != nil {
		t.Fatalf("verify migration 000048 tables: %v", err)
	}
	if readyTables != 5 {
		t.Fatalf("migration 000048 is not fully applied: found %d of 5 required tables", readyTables)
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
	inboxAttemptCount := func(eventID, consumer string) int {
		t.Helper()
		var attempts int
		if err := systemPool.QueryRow(ctx,
			"SELECT attempt_count FROM public.platform_event_inbox WHERE event_id = $1::uuid AND consumer_name = $2",
			eventID, consumer).Scan(&attempts); err != nil {
			t.Fatal(err)
		}
		return attempts
	}

	// Duplicate event IDs are rejected and the failed append rolls back its
	// aggregate sequence allocation. Duplicate consumer names are collapsed
	// into one immutable target.
	duplicateIngress := appendEvent(newEvent("duplicate-ingress-"+eventingID()), "duplicate-consumer", "duplicate-consumer")
	var duplicateTargets int
	if err := systemPool.QueryRow(ctx, `
		SELECT count(*) FROM public.platform_event_outbox_targets
		WHERE event_id = $1::uuid AND consumer_name = 'duplicate-consumer'
	`, duplicateIngress.EventID).Scan(&duplicateTargets); err != nil {
		t.Fatal(err)
	}
	if duplicateTargets != 1 {
		t.Fatalf("duplicate consumer target count = %d, want 1", duplicateTargets)
	}
	duplicateErr := runner.Within(ctx, func(txCtx context.Context) error {
		_, appendErr := store.Append(txCtx, duplicateIngress, []string{"duplicate-consumer"})
		return appendErr
	})
	var duplicatePGError *pgconn.PgError
	if !errors.As(duplicateErr, &duplicatePGError) || duplicatePGError.Code != "23505" {
		t.Fatalf("repeated event UUID append error = %v, want PostgreSQL unique_violation", duplicateErr)
	}
	if eventCount(duplicateIngress.EventID) != 1 {
		t.Fatalf("duplicate ingress created %d Outbox rows, want 1", eventCount(duplicateIngress.EventID))
	}
	duplicateSequenceProbe := appendEvent(newEvent(duplicateIngress.AggregateID), "duplicate-sequence-probe-consumer")
	if duplicateSequenceProbe.SequenceNumber != 2 {
		t.Fatalf("duplicate append did not roll back aggregate sequence: next sequence=%d, want 2",
			duplicateSequenceProbe.SequenceNumber)
	}
	dispatched, err := store.Dispatch(ctx, 100)
	if err != nil || dispatched != 2 {
		t.Fatalf("dispatch duplicate-ingress and sequence-probe events = %d, %v; want two deliveries", dispatched, err)
	}
	dispatchedAgain, err := store.Dispatch(ctx, 100)
	if err != nil || dispatchedAgain != 0 || deliveryCount(duplicateIngress.EventID, "duplicate-consumer") != 1 {
		t.Fatalf("repeated dispatch was not idempotent: dispatched=%d err=%v rows=%d",
			dispatchedAgain, err, deliveryCount(duplicateIngress.EventID, "duplicate-consumer"))
	}
	duplicateDelivery, err := store.Claim(ctx, "duplicate-consumer", "duplicate-worker", 1, time.Minute, 3)
	if err != nil || len(duplicateDelivery) != 1 {
		t.Fatalf("claim duplicate-ingress delivery = %d, %v", len(duplicateDelivery), err)
	}
	var duplicateHandlerCalls atomic.Int32
	duplicateHandler := func(context.Context, eventing.Envelope) error {
		duplicateHandlerCalls.Add(1)
		return nil
	}
	if err := store.Process(ctx, duplicateDelivery[0], duplicateHandler); err != nil {
		t.Fatalf("process duplicate-ingress delivery: %v", err)
	}
	if err := store.Process(ctx, duplicateDelivery[0], duplicateHandler); err != nil {
		t.Fatalf("acknowledge redelivery of processed Inbox event: %v", err)
	}
	if duplicateHandlerCalls.Load() != 1 || inboxCount(duplicateIngress.EventID, "duplicate-consumer") != 1 ||
		deliveryStatus(duplicateIngress.EventID, "duplicate-consumer") != "delivered" {
		t.Fatalf("duplicate processing was not deduplicated: handler calls=%d Inbox rows=%d delivery=%s",
			duplicateHandlerCalls.Load(), inboxCount(duplicateIngress.EventID, "duplicate-consumer"),
			deliveryStatus(duplicateIngress.EventID, "duplicate-consumer"))
	}
	if err := store.Replay(ctx, duplicateIngress.EventID, "duplicate-consumer"); !errors.Is(err, eventing.ErrNoReplayableDelivery) {
		t.Fatalf("Replay() accepted an already processed event: %v", err)
	}
	sequenceProbeDelivery, err := store.Claim(ctx, "duplicate-sequence-probe-consumer", "sequence-probe-worker", 1, time.Minute, 3)
	if err != nil || len(sequenceProbeDelivery) != 1 || sequenceProbeDelivery[0].Event.SequenceNumber != 2 {
		t.Fatalf("claim aggregate sequence probe = %+v, %v", sequenceProbeDelivery, err)
	}
	if err := store.Process(ctx, sequenceProbeDelivery[0], func(context.Context, eventing.Envelope) error { return nil }); err != nil {
		t.Fatalf("process aggregate sequence probe: %v", err)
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
	renewed, err := store.RenewLease(ctx, claimedForRenew[0], 2*time.Minute)
	if err != nil || !renewed {
		t.Fatalf("RenewLease() successful path: renewed=%v err=%v", renewed, err)
	}
	if leaseAfterRollback.Equal(deliveryLeaseUntil(claimRollbackEvent.EventID, "claim-transaction-consumer")) {
		t.Fatal("RenewLease() successful call did not extend the durable lease")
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
	sequenceAfterRollback := appendEvent(newEvent(rolledBack.AggregateID), "rollback-sequence-consumer")
	if sequenceAfterRollback.SequenceNumber != 1 {
		t.Fatalf("Append() rollback did not roll back aggregate sequence: next sequence=%d, want 1",
			sequenceAfterRollback.SequenceNumber)
	}
	if _, err := store.Dispatch(ctx, 10); err != nil {
		t.Fatalf("dispatch aggregate rollback sentinel: %v", err)
	}
	sequenceSentinelLease, err := store.Claim(ctx, "rollback-sequence-consumer", "rollback-sequence-worker", 1, time.Minute, 3)
	if err != nil || len(sequenceSentinelLease) != 1 {
		t.Fatalf("claim aggregate rollback sentinel = %d, %v", len(sequenceSentinelLease), err)
	}
	if err := store.Process(ctx, sequenceSentinelLease[0], func(context.Context, eventing.Envelope) error { return nil }); err != nil {
		t.Fatalf("process aggregate rollback sentinel: %v", err)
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
	if deliveryAttemptCount(committed.EventID, "consumer-b") != 1 ||
		inboxStatus(committed.EventID, "consumer-b") != "failed" ||
		inboxAttemptCount(committed.EventID, "consumer-b") != 0 {
		t.Fatalf("Replay() did not reset attempt state before processing: delivery attempts=%d Inbox attempts=%d Inbox status=%s",
			deliveryAttemptCount(committed.EventID, "consumer-b"),
			inboxAttemptCount(committed.EventID, "consumer-b"), inboxStatus(committed.EventID, "consumer-b"))
	}
	if err := store.Process(ctx, replayed[0], func(context.Context, eventing.Envelope) error { return nil }); err != nil {
		t.Fatalf("process replayed consumer-b: %v", err)
	}
	if deliveryStatus(committed.EventID, "consumer-b") != "delivered" ||
		inboxStatus(committed.EventID, "consumer-b") != "processed" ||
		inboxAttemptCount(committed.EventID, "consumer-b") != 1 {
		t.Fatalf("replayed delivery did not finish: delivery=%s Inbox=%s attempts=%d",
			deliveryStatus(committed.EventID, "consumer-b"), inboxStatus(committed.EventID, "consumer-b"),
			inboxAttemptCount(committed.EventID, "consumer-b"))
	}
	if err := store.Replay(ctx, committed.EventID, "consumer-b"); !errors.Is(err, eventing.ErrNoReplayableDelivery) {
		t.Fatalf("Replay() accepted an already processed Inbox event: %v", err)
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
	retryPolicy := eventing.RetryPolicy{MaxAttempts: 2, InitialDelay: time.Minute, MaximumDelay: time.Minute}
	if err := store.Fail(ctx, firstAttempt[0], retryFailure, false, retryPolicy); err != nil {
		t.Fatal(err)
	}
	if got := deliveryStatus(retryEvent.EventID, "retry-consumer"); got != "retry" {
		t.Fatalf("retry status = %s, want retry", got)
	}
	makeDeliveryImmediatelyAvailable(t, ctx, systemPool, retryEvent.EventID, "retry-consumer")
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
	if got := deliveryAttemptCount(retryEvent.EventID, "retry-consumer"); got != 2 {
		t.Fatalf("retry limit attempt count = %d, want 2", got)
	}
	var retryErrorMessage string
	if err := systemPool.QueryRow(ctx, `
		SELECT last_error->>'message' FROM public.platform_event_inbox
		WHERE event_id = $1::uuid AND consumer_name = 'retry-consumer'
	`, retryEvent.EventID).Scan(&retryErrorMessage); err != nil {
		t.Fatal(err)
	}
	if retryErrorMessage != retryFailure.Error() {
		t.Fatalf("durable Inbox failure message = %q, want %q", retryErrorMessage, retryFailure.Error())
	}

	// Permanent failures enter DLQ immediately, independent of the attempt limit.
	permanentEvent := appendEvent(newEvent("permanent-failure-"+eventingID()), "permanent-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	permanentLease, err := store.Claim(ctx, "permanent-consumer", "permanent-worker", 1, time.Minute, 5)
	if err != nil || len(permanentLease) != 1 {
		t.Fatalf("claim permanent failure event = %d, %v", len(permanentLease), err)
	}
	if err := store.Fail(ctx, permanentLease[0], errors.New("non-retryable payload"), true,
		eventing.RetryPolicy{MaxAttempts: 5, InitialDelay: time.Minute, MaximumDelay: time.Minute}); err != nil {
		t.Fatalf("record permanent failure: %v", err)
	}
	if deliveryStatus(permanentEvent.EventID, "permanent-consumer") != "dead_letter" ||
		deliveryAttemptCount(permanentEvent.EventID, "permanent-consumer") != 1 ||
		inboxStatus(permanentEvent.EventID, "permanent-consumer") != "failed" {
		t.Fatalf("permanent failure state incorrect: delivery=%s attempts=%d inbox=%s",
			deliveryStatus(permanentEvent.EventID, "permanent-consumer"),
			deliveryAttemptCount(permanentEvent.EventID, "permanent-consumer"),
			inboxStatus(permanentEvent.EventID, "permanent-consumer"))
	}
	if err := store.Replay(ctx, permanentEvent.EventID, "permanent-consumer"); err != nil {
		t.Fatalf("replay permanent DLQ event: %v", err)
	}
	if deliveryStatus(permanentEvent.EventID, "permanent-consumer") != "pending" ||
		deliveryAttemptCount(permanentEvent.EventID, "permanent-consumer") != 0 ||
		inboxStatus(permanentEvent.EventID, "permanent-consumer") != "failed" ||
		inboxAttemptCount(permanentEvent.EventID, "permanent-consumer") != 0 {
		t.Fatalf("Replay() did not reset permanent DLQ state: delivery=%s delivery attempts=%d inbox=%s inbox attempts=%d",
			deliveryStatus(permanentEvent.EventID, "permanent-consumer"),
			deliveryAttemptCount(permanentEvent.EventID, "permanent-consumer"),
			inboxStatus(permanentEvent.EventID, "permanent-consumer"),
			inboxAttemptCount(permanentEvent.EventID, "permanent-consumer"))
	}

	// 9-10, 18: a lease is fenced by its token and can be reclaimed after
	// expiration by a newly constructed store (process restart simulation).
	recoveryEvent := appendEvent(newEvent("recovery-"+eventingID()), "recovery-consumer", "stale-effect-marker")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	expiredLease, err := store.Claim(ctx, "recovery-consumer", "worker-before-restart", 1, 50*time.Millisecond, 3)
	if err != nil || len(expiredLease) != 1 {
		t.Fatalf("claim expiring lease = %d, %v", len(expiredLease), err)
	}
	expireEventLease(t, ctx, systemPool, expiredLease[0].Event.EventID, "recovery-consumer")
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
	var staleHandlerCalls atomic.Int32
	staleProcessErr := store.Process(ctx, expiredLease[0], func(handlerCtx context.Context, event eventing.Envelope) error {
		staleHandlerCalls.Add(1)
		executor, ok := platformpostgres.ExecutorFromContext(handlerCtx)
		if !ok {
			return eventing.ErrNoActiveTransaction
		}
		_, updateErr := executor.Exec(handlerCtx, `
			UPDATE public.platform_event_deliveries
			SET attempt_count = attempt_count + 1
			WHERE event_id = $1::uuid AND consumer_name = 'stale-effect-marker'
		`, event.EventID)
		return updateErr
	})
	if !errors.Is(staleProcessErr, eventing.ErrLeaseLost) {
		t.Fatalf("stale worker Process() error = %v, want ErrLeaseLost", staleProcessErr)
	}
	var staleEffectAttempts int
	if err := systemPool.QueryRow(ctx, `
		SELECT attempt_count FROM public.platform_event_deliveries
		WHERE event_id = $1::uuid AND consumer_name = 'stale-effect-marker'
	`, recoveryEvent.EventID).Scan(&staleEffectAttempts); err != nil {
		t.Fatal(err)
	}
	if staleHandlerCalls.Load() != 1 || staleEffectAttempts != 0 || inboxCount(expiredLease[0].Event.EventID, "recovery-consumer") != 0 {
		t.Fatalf("stale Process() escaped lease-fenced rollback: handler calls=%d marker attempts=%d Inbox rows=%d",
			staleHandlerCalls.Load(), staleEffectAttempts, inboxCount(expiredLease[0].Event.EventID, "recovery-consumer"))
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
	expireEventLease(t, ctx, systemPool, lastAttempt[0].Event.EventID, "expired-limit-consumer")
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
	if got := deliveryAttemptCount(lastAttempt[0].Event.EventID, "expired-limit-consumer"); got != 1 {
		t.Fatalf("expired max-attempt delivery attempts = %d, want 1", got)
	}
	var expiredErrorType string
	if err := systemPool.QueryRow(ctx, `
		SELECT last_error->>'reason'
		FROM public.platform_event_deliveries
		WHERE event_id = $1::uuid AND consumer_name = 'expired-limit-consumer'
	`, lastAttempt[0].Event.EventID).Scan(&expiredErrorType); err != nil {
		t.Fatal(err)
	}
	if expiredErrorType != "lease_expired_at_attempt_limit" {
		t.Fatalf("expired lease dead-letter reason = %q", expiredErrorType)
	}

	// Concurrent Process calls with one lease must commit the Inbox handler
	// effect once. The second transaction contends on the Inbox primary key.
	concurrentProcessEvent := appendEvent(newEvent("concurrent-process-"+eventingID()), "concurrent-process-consumer", "concurrent-effect-marker")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	concurrentProcessLease, err := store.Claim(ctx, "concurrent-process-consumer", "shared-worker", 1, time.Minute, 3)
	if err != nil || len(concurrentProcessLease) != 1 {
		t.Fatalf("claim concurrent Process event = %d, %v", len(concurrentProcessLease), err)
	}
	var concurrentHandlerCalls atomic.Int32
	handlerEntered := make(chan struct{})
	releaseHandler := make(chan struct{})
	var handlerEnteredOnce sync.Once
	concurrentHandler := func(handlerCtx context.Context, event eventing.Envelope) error {
		concurrentHandlerCalls.Add(1)
		executor, ok := platformpostgres.ExecutorFromContext(handlerCtx)
		if !ok {
			return eventing.ErrNoActiveTransaction
		}
		tag, updateErr := executor.Exec(handlerCtx, `
			UPDATE public.platform_event_deliveries
			SET attempt_count = attempt_count + 1
			WHERE event_id = $1::uuid AND consumer_name = 'concurrent-effect-marker'
		`, event.EventID)
		if updateErr != nil {
			return updateErr
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("concurrent handler effect updated %d aggregate rows, want 1", tag.RowsAffected())
		}
		handlerEnteredOnce.Do(func() { close(handlerEntered) })
		<-releaseHandler
		return nil
	}
	startConcurrentProcess := make(chan struct{})
	processErrors := make(chan error, 2)
	var processWG sync.WaitGroup
	for i := 0; i < 2; i++ {
		processWG.Add(1)
		go func() {
			defer processWG.Done()
			<-startConcurrentProcess
			processErrors <- store.Process(ctx, concurrentProcessLease[0], concurrentHandler)
		}()
	}
	close(startConcurrentProcess)
	select {
	case <-handlerEntered:
	case <-ctx.Done():
		t.Fatalf("concurrent Process handler did not start: %v", ctx.Err())
	}
	close(releaseHandler)
	processWG.Wait()
	close(processErrors)
	for processErr := range processErrors {
		if processErr != nil {
			t.Errorf("concurrent duplicate Process() failed: %v", processErr)
		}
	}
	var concurrentEffectCount int
	if err := systemPool.QueryRow(ctx, `
		SELECT attempt_count FROM public.platform_event_deliveries
		WHERE event_id = $1::uuid AND consumer_name = 'concurrent-effect-marker'
	`, concurrentProcessEvent.EventID).Scan(&concurrentEffectCount); err != nil {
		t.Fatal(err)
	}
	if concurrentHandlerCalls.Load() != 1 || concurrentEffectCount != 1 ||
		inboxStatus(concurrentProcessEvent.EventID, "concurrent-process-consumer") != "processed" ||
		deliveryStatus(concurrentProcessEvent.EventID, "concurrent-process-consumer") != "delivered" {
		t.Fatalf("concurrent Process did not deduplicate: handler calls=%d aggregate effect=%d Inbox=%s delivery=%s",
			concurrentHandlerCalls.Load(), concurrentEffectCount,
			inboxStatus(concurrentProcessEvent.EventID, "concurrent-process-consumer"),
			deliveryStatus(concurrentProcessEvent.EventID, "concurrent-process-consumer"))
	}

	// Concurrent Fail/Process transitions are serialized by the Inbox and
	// Delivery rows. Exactly one worker may commit a state transition.
	transitionEvent := appendEvent(newEvent("concurrent-transition-"+eventingID()), "transition-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatal(err)
	}
	transitionLease, err := store.Claim(ctx, "transition-consumer", "transition-worker", 1, time.Minute, 3)
	if err != nil || len(transitionLease) != 1 {
		t.Fatalf("claim concurrent transition event = %d, %v", len(transitionLease), err)
	}
	startTransition := make(chan struct{})
	transitionErrors := make(chan error, 2)
	var transitionWG sync.WaitGroup
	transitionWG.Add(2)
	go func() {
		defer transitionWG.Done()
		<-startTransition
		transitionErrors <- store.Process(ctx, transitionLease[0], func(context.Context, eventing.Envelope) error { return nil })
	}()
	go func() {
		defer transitionWG.Done()
		<-startTransition
		transitionErrors <- store.Fail(ctx, transitionLease[0], errors.New("competing transition failure"), false,
			eventing.RetryPolicy{MaxAttempts: 3, InitialDelay: time.Minute, MaximumDelay: time.Minute})
	}()
	close(startTransition)
	transitionWG.Wait()
	close(transitionErrors)
	transitionSuccesses, transitionLeaseLost := 0, 0
	for transitionErr := range transitionErrors {
		if transitionErr == nil {
			transitionSuccesses++
		} else if errors.Is(transitionErr, eventing.ErrLeaseLost) {
			transitionLeaseLost++
		} else {
			t.Errorf("unexpected concurrent transition error: %v", transitionErr)
		}
	}
	if transitionSuccesses != 1 || transitionLeaseLost != 1 {
		t.Fatalf("concurrent Process/Fail transitions: successes=%d lease_lost=%d, want 1/1",
			transitionSuccesses, transitionLeaseLost)
	}
	transitionDeliveryStatus := deliveryStatus(transitionEvent.EventID, "transition-consumer")
	transitionInboxStatus := inboxStatus(transitionEvent.EventID, "transition-consumer")
	if (transitionDeliveryStatus == "delivered" && transitionInboxStatus != "processed") ||
		((transitionDeliveryStatus == "retry" || transitionDeliveryStatus == "dead_letter") && transitionInboxStatus != "failed") {
		t.Fatalf("concurrent transition left inconsistent state: delivery=%s Inbox=%s",
			transitionDeliveryStatus, transitionInboxStatus)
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
	const concurrentEventCount = 32
	const concurrentWorkerCount = 8
	var concurrentEvents []eventing.Envelope
	if err := runner.Within(ctx, func(txCtx context.Context) error {
		for i := 0; i < concurrentEventCount; i++ {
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
	errs := make(chan error, concurrentEventCount*concurrentWorkerCount)
	startClaims := make(chan struct{})
	readyClaims := make(chan struct{}, concurrentWorkerCount)
	for workerIndex := 0; workerIndex < concurrentWorkerCount; workerIndex++ {
		workerID := fmt.Sprintf("parallel-worker-%d", workerIndex)
		wg.Add(1)
		go func(workerID string) {
			defer wg.Done()
			readyClaims <- struct{}{}
			<-startClaims
			items, claimErr := store.Claim(ctx, "parallel-consumer", workerID, concurrentEventCount/concurrentWorkerCount, time.Minute, 3)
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
	for workerIndex := 0; workerIndex < concurrentWorkerCount; workerIndex++ {
		<-readyClaims
	}
	close(startClaims)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if len(claimedIDs) != len(concurrentEvents) {
		t.Fatalf("concurrent workers claimed %d of %d independent deliveries", len(claimedIDs), len(concurrentEvents))
	}
	for _, expected := range concurrentEvents {
		if !claimedIDs[expected.EventID] {
			t.Errorf("concurrent workers did not claim event %s", expected.EventID)
		}
	}

	// Worker restart: a process may die after leasing but before running the
	// handler. Reclaiming the expired lease increments attempts and completes
	// the same durable delivery without losing the event.
	restartEvent := appendEvent(newEvent("worker-restart-"+eventingID()), "worker-restart-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatalf("dispatch worker restart event: %v", err)
	}
	abandonedLease, err := store.Claim(ctx, "worker-restart-consumer", "worker-before-crash", 1, time.Minute, 3)
	if err != nil || len(abandonedLease) != 1 {
		t.Fatalf("claim event before simulated worker crash = %d, %v", len(abandonedLease), err)
	}
	expireEventLease(t, ctx, systemPool, restartEvent.EventID, "worker-restart-consumer")
	restartRegistry := eventing.NewRegistry()
	var restartHandlerCalls atomic.Int32
	if err := restartRegistry.Register(eventing.Consumer{
		Name:          "worker-restart-consumer",
		Subscriptions: []eventing.Subscription{{EventType: restartEvent.EventType, MinVersion: 1, MaxVersion: 1}},
		Handler: func(context.Context, eventing.Envelope) error {
			restartHandlerCalls.Add(1)
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	restartedWorker, err := eventing.NewWorker(store, restartRegistry, eventing.WorkerOptions{
		ConsumerName:  "worker-restart-consumer",
		WorkerID:      "worker-after-restart",
		BatchSize:     1,
		PollInterval:  time.Millisecond,
		LeaseDuration: time.Minute,
		Retry:         eventing.RetryPolicy{MaxAttempts: 3, InitialDelay: time.Minute, MaximumDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := restartedWorker.RunOnce(ctx); err != nil || processed != 1 {
		t.Fatalf("restarted worker processed=%d err=%v, want 1/nil", processed, err)
	}
	if got := deliveryStatus(restartEvent.EventID, "worker-restart-consumer"); got != "delivered" ||
		deliveryAttemptCount(restartEvent.EventID, "worker-restart-consumer") != 2 ||
		inboxStatus(restartEvent.EventID, "worker-restart-consumer") != "processed" ||
		restartHandlerCalls.Load() != 1 {
		t.Fatalf("restart recovery failed: status=%s attempts=%d inbox=%s calls=%d",
			got, deliveryAttemptCount(restartEvent.EventID, "worker-restart-consumer"),
			inboxStatus(restartEvent.EventID, "worker-restart-consumer"), restartHandlerCalls.Load())
	}

	// A real PostgreSQL backend disconnect during handler execution rolls back
	// the handler's database effect and Inbox transaction. The old lease can be
	// expired deterministically and a replacement worker completes the event.
	disconnectEvent := appendEvent(newEvent("worker-disconnect-"+eventingID()), "worker-disconnect-consumer")
	disconnectMarker := appendEvent(newEvent("worker-disconnect-marker-"+eventingID()), "worker-disconnect-effect-marker")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatalf("dispatch worker disconnect events: %v", err)
	}
	disconnectLease, err := store.Claim(ctx, "worker-disconnect-consumer", "worker-with-disconnected-db", 1, time.Minute, 3)
	if err != nil || len(disconnectLease) != 1 {
		t.Fatalf("claim before PostgreSQL disconnect = %d, %v", len(disconnectLease), err)
	}
	disconnectErr := store.Process(ctx, disconnectLease[0], func(handlerCtx context.Context, event eventing.Envelope) error {
		executor, ok := platformpostgres.ExecutorFromContext(handlerCtx)
		if !ok {
			return eventing.ErrNoActiveTransaction
		}
		tag, err := executor.Exec(handlerCtx, `
			UPDATE public.platform_event_deliveries
			SET attempt_count = attempt_count + 1
			WHERE event_id = $1::uuid AND consumer_name = 'worker-disconnect-effect-marker'
		`, disconnectMarker.EventID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("disconnect marker update affected %d rows, want 1", tag.RowsAffected())
		}
		var backendPID int32
		if err := executor.QueryRow(handlerCtx, "SELECT pg_backend_pid()").Scan(&backendPID); err != nil {
			return err
		}
		var terminated bool
		if err := systemPool.QueryRow(ctx, "SELECT pg_terminate_backend($1)", backendPID).Scan(&terminated); err != nil {
			return err
		}
		if !terminated {
			return fmt.Errorf("PostgreSQL did not terminate event worker backend %d", backendPID)
		}
		return nil
	})
	if disconnectErr == nil || !eventing.IsRetryableStoreError(disconnectErr) {
		t.Fatalf("processing after pg_terminate_backend error=%v, want a retryable PostgreSQL disconnect", disconnectErr)
	}
	if got := deliveryStatus(disconnectEvent.EventID, "worker-disconnect-consumer"); got != "leased" ||
		inboxCount(disconnectEvent.EventID, "worker-disconnect-consumer") != 0 ||
		deliveryAttemptCount(disconnectEvent.EventID, "worker-disconnect-consumer") != 1 ||
		deliveryAttemptCount(disconnectMarker.EventID, "worker-disconnect-effect-marker") != 0 {
		t.Fatalf("disconnect did not roll back handler transaction: delivery=%s inbox_rows=%d attempts=%d marker_effect=%d",
			got, inboxCount(disconnectEvent.EventID, "worker-disconnect-consumer"),
			deliveryAttemptCount(disconnectEvent.EventID, "worker-disconnect-consumer"),
			deliveryAttemptCount(disconnectMarker.EventID, "worker-disconnect-effect-marker"))
	}
	expireEventLease(t, ctx, systemPool, disconnectEvent.EventID, "worker-disconnect-consumer")
	disconnectRegistry := eventing.NewRegistry()
	var recoveredHandlerCalls atomic.Int32
	if err := disconnectRegistry.Register(eventing.Consumer{
		Name:          "worker-disconnect-consumer",
		Subscriptions: []eventing.Subscription{{EventType: disconnectEvent.EventType, MinVersion: 1, MaxVersion: 1}},
		Handler: func(handlerCtx context.Context, event eventing.Envelope) error {
			recoveredHandlerCalls.Add(1)
			executor, ok := platformpostgres.ExecutorFromContext(handlerCtx)
			if !ok {
				return eventing.ErrNoActiveTransaction
			}
			tag, err := executor.Exec(handlerCtx, `
				UPDATE public.platform_event_deliveries
				SET attempt_count = attempt_count + 1
				WHERE event_id = $1::uuid AND consumer_name = 'worker-disconnect-effect-marker'
			`, disconnectMarker.EventID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return fmt.Errorf("recovered effect update affected %d rows, want 1", tag.RowsAffected())
			}
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	recoveryWorker, err := eventing.NewWorker(store, disconnectRegistry, eventing.WorkerOptions{
		ConsumerName:  "worker-disconnect-consumer",
		WorkerID:      "worker-after-database-reconnect",
		BatchSize:     1,
		PollInterval:  time.Millisecond,
		LeaseDuration: time.Minute,
		Retry:         eventing.RetryPolicy{MaxAttempts: 3, InitialDelay: time.Minute, MaximumDelay: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := recoveryWorker.RunOnce(ctx); err != nil || processed != 1 {
		t.Fatalf("worker after PostgreSQL reconnect processed=%d err=%v", processed, err)
	}
	if got := deliveryStatus(disconnectEvent.EventID, "worker-disconnect-consumer"); got != "delivered" ||
		deliveryAttemptCount(disconnectEvent.EventID, "worker-disconnect-consumer") != 2 ||
		inboxStatus(disconnectEvent.EventID, "worker-disconnect-consumer") != "processed" ||
		deliveryAttemptCount(disconnectMarker.EventID, "worker-disconnect-effect-marker") != 1 ||
		recoveredHandlerCalls.Load() != 1 {
		t.Fatalf("database disconnect recovery failed: status=%s attempts=%d inbox=%s marker_effect=%d handler_calls=%d",
			got, deliveryAttemptCount(disconnectEvent.EventID, "worker-disconnect-consumer"),
			inboxStatus(disconnectEvent.EventID, "worker-disconnect-consumer"),
			deliveryAttemptCount(disconnectMarker.EventID, "worker-disconnect-effect-marker"), recoveredHandlerCalls.Load())
	}

	// Cancellation while a handler is executing rolls back its partial database
	// work. The worker persists a retry using a bounded detached cleanup context;
	// a subsequent attempt commits the business effect exactly once.
	stopEvent := appendEvent(newEvent("worker-stop-"+eventingID()), "worker-stop-consumer")
	stopMarker := appendEvent(newEvent("worker-stop-marker-"+eventingID()), "worker-stop-effect-marker")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatalf("dispatch worker stop events: %v", err)
	}
	stopRegistry := eventing.NewRegistry()
	var stopHandlerCalls atomic.Int32
	stopHandlerEntered := make(chan struct{})
	var stopHandlerEnteredOnce sync.Once
	if err := stopRegistry.Register(eventing.Consumer{
		Name:          "worker-stop-consumer",
		Subscriptions: []eventing.Subscription{{EventType: stopEvent.EventType, MinVersion: 1, MaxVersion: 1}},
		Handler: func(handlerCtx context.Context, event eventing.Envelope) error {
			call := stopHandlerCalls.Add(1)
			executor, ok := platformpostgres.ExecutorFromContext(handlerCtx)
			if !ok {
				return eventing.ErrNoActiveTransaction
			}
			tag, err := executor.Exec(handlerCtx, `
				UPDATE public.platform_event_deliveries
				SET attempt_count = attempt_count + 1
				WHERE event_id = $1::uuid AND consumer_name = 'worker-stop-effect-marker'
			`, stopMarker.EventID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return fmt.Errorf("stop marker update affected %d rows, want 1", tag.RowsAffected())
			}
			if call == 1 {
				stopHandlerEnteredOnce.Do(func() { close(stopHandlerEntered) })
				<-handlerCtx.Done()
				return handlerCtx.Err()
			}
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	stopWorker, err := eventing.NewWorker(store, stopRegistry, eventing.WorkerOptions{
		ConsumerName:  "worker-stop-consumer",
		WorkerID:      "worker-stopped-in-handler",
		BatchSize:     1,
		PollInterval:  time.Millisecond,
		LeaseDuration: time.Minute,
		Retry:         eventing.RetryPolicy{MaxAttempts: 3, InitialDelay: time.Hour, MaximumDelay: time.Hour},
	})
	if err != nil {
		t.Fatal(err)
	}
	stopCtx, stopCancel := context.WithCancel(ctx)
	stopResult := make(chan struct {
		count int
		err   error
	}, 1)
	go func() {
		count, runErr := stopWorker.RunOnce(stopCtx)
		stopResult <- struct {
			count int
			err   error
		}{count: count, err: runErr}
	}()
	select {
	case <-stopHandlerEntered:
	case <-ctx.Done():
		t.Fatalf("worker handler did not start before cancellation: %v", ctx.Err())
	}
	stopCancel()
	select {
	case result := <-stopResult:
		if result.err != nil || result.count != 1 {
			t.Fatalf("worker stopped during handler: processed=%d err=%v", result.count, result.err)
		}
	case <-ctx.Done():
		t.Fatalf("worker did not stop after context cancellation: %v", ctx.Err())
	}
	if got := deliveryStatus(stopEvent.EventID, "worker-stop-consumer"); got != "retry" ||
		inboxStatus(stopEvent.EventID, "worker-stop-consumer") != "failed" ||
		deliveryAttemptCount(stopMarker.EventID, "worker-stop-effect-marker") != 0 {
		t.Fatalf("worker cancellation did not roll back/retry: delivery=%s inbox=%s effect=%d",
			got, inboxStatus(stopEvent.EventID, "worker-stop-consumer"),
			deliveryAttemptCount(stopMarker.EventID, "worker-stop-effect-marker"))
	}
	makeDeliveryImmediatelyAvailable(t, ctx, systemPool, stopEvent.EventID, "worker-stop-consumer")
	if processed, err := stopWorker.RunOnce(ctx); err != nil || processed != 1 {
		t.Fatalf("worker retry after cancellation processed=%d err=%v", processed, err)
	}
	if got := deliveryStatus(stopEvent.EventID, "worker-stop-consumer"); got != "delivered" ||
		deliveryAttemptCount(stopEvent.EventID, "worker-stop-consumer") != 2 ||
		inboxStatus(stopEvent.EventID, "worker-stop-consumer") != "processed" ||
		deliveryAttemptCount(stopMarker.EventID, "worker-stop-effect-marker") != 1 ||
		stopHandlerCalls.Load() != 2 {
		t.Fatalf("worker cancellation retry failed: delivery=%s attempts=%d inbox=%s effect=%d calls=%d",
			got, deliveryAttemptCount(stopEvent.EventID, "worker-stop-consumer"),
			inboxStatus(stopEvent.EventID, "worker-stop-consumer"),
			deliveryAttemptCount(stopMarker.EventID, "worker-stop-effect-marker"), stopHandlerCalls.Load())
	}

	// Run survives a transient store disconnect and continues against the real
	// PostgreSQL store. The one-shot failure is deterministic; persistence,
	// leasing, handler work and acknowledgement are still performed by PostgreSQL.
	runRecoveryEvent := appendEvent(newEvent("worker-run-recovery-"+eventingID()), "worker-run-recovery-consumer")
	if _, err := store.Dispatch(ctx, 100); err != nil {
		t.Fatalf("dispatch worker Run recovery event: %v", err)
	}
	runRegistry := eventing.NewRegistry()
	runHandlerDone := make(chan struct{})
	var runHandlerOnce sync.Once
	if err := runRegistry.Register(eventing.Consumer{
		Name:          "worker-run-recovery-consumer",
		Subscriptions: []eventing.Subscription{{EventType: runRecoveryEvent.EventType, MinVersion: 1, MaxVersion: 1}},
		Handler: func(context.Context, eventing.Envelope) error {
			runHandlerOnce.Do(func() { close(runHandlerDone) })
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	faultStore := &transientFirstClaimStore{DeliveryStore: store}
	reportedStoreErrors := make(chan error, 1)
	runWorker, err := eventing.NewWorker(faultStore, runRegistry, eventing.WorkerOptions{
		ConsumerName:  "worker-run-recovery-consumer",
		WorkerID:      "worker-run-recovers",
		BatchSize:     1,
		PollInterval:  time.Millisecond,
		LeaseDuration: time.Minute,
		Retry:         eventing.RetryPolicy{MaxAttempts: 3, InitialDelay: time.Minute, MaximumDelay: time.Minute},
		OnError: func(err error) {
			select {
			case reportedStoreErrors <- err:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, runCancel := context.WithCancel(ctx)
	runDone := make(chan error, 1)
	go func() { runDone <- runWorker.Run(runCtx) }()
	select {
	case <-runHandlerDone:
	case <-ctx.Done():
		t.Fatalf("worker Run did not resume after transient storage failure: %v", ctx.Err())
	}
	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	waitForEventingDeliveryStatus(t, waitCtx, systemPool, runRecoveryEvent.EventID, "worker-run-recovery-consumer", "delivered")
	waitCancel()
	runCancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("worker Run returned after graceful cancellation: %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("worker Run did not stop after cancellation: %v", ctx.Err())
	}
	select {
	case reported := <-reportedStoreErrors:
		if !eventing.IsRetryableStoreError(reported) {
			t.Fatalf("worker OnError reported a non-retryable error: %v", reported)
		}
	default:
		t.Fatal("worker Run did not report the transient storage error")
	}
	if got := deliveryStatus(runRecoveryEvent.EventID, "worker-run-recovery-consumer"); got != "delivered" ||
		inboxStatus(runRecoveryEvent.EventID, "worker-run-recovery-consumer") != "processed" ||
		!faultStore.failed.Load() {
		t.Fatalf("worker Run did not recover durable delivery after disconnect: delivery=%s inbox=%s fault_injected=%v",
			got, inboxStatus(runRecoveryEvent.EventID, "worker-run-recovery-consumer"), faultStore.failed.Load())
	}

	// The disposable test database retains its rows until the CI container is removed.
}

func newEventingIntegrationPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL eventing integration pool config: %w", err)
	}
	config.MaxConns = 16
	config.MinConns = 1
	return pgxpool.NewWithConfig(ctx, config)
}

func validateEventingIntegrationURL(t *testing.T, raw, expectedUser string) {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s integration database URL: %v", expectedUser, err)
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		t.Fatalf("%s integration URL must use postgres/postgresql scheme", expectedUser)
	}
	if parsed.User == nil {
		t.Fatalf("%s integration URL must include a dedicated role", expectedUser)
	}
	user := parsed.User.Username()
	password, passwordSet := parsed.User.Password()
	if user != expectedUser || !passwordSet || password == "" {
		t.Fatalf("%s integration URL must authenticate as %s with a password (got user %q)",
			expectedUser, expectedUser, user)
	}
	host := parsed.Hostname()
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		t.Fatalf("%s integration URL host %q is not loopback; production/dev hosts are forbidden", expectedUser, host)
	}
	if strings.TrimPrefix(parsed.Path, "/") != "bible_platform_eventing_test" {
		t.Fatalf("%s integration URL must target the disposable bible_platform_eventing_test database", expectedUser)
	}
}

type eventingDatabaseIdentity struct {
	CurrentUser     string
	Database        string
	DatabaseOID     int64
	ServerAddress   string
	ServerPort      int32
	PostmasterStart time.Time
}

func readEventingDatabaseIdentity(t *testing.T, ctx context.Context, pool *pgxpool.Pool) eventingDatabaseIdentity {
	t.Helper()
	var identity eventingDatabaseIdentity
	err := pool.QueryRow(ctx, `
		SELECT current_user,
		       current_database(),
		       (SELECT oid::bigint FROM pg_database WHERE datname = current_database()),
		       COALESCE(inet_server_addr()::text, ''),
		       COALESCE(inet_server_port(), 0),
		       pg_postmaster_start_time()
	`).Scan(
		&identity.CurrentUser,
		&identity.Database,
		&identity.DatabaseOID,
		&identity.ServerAddress,
		&identity.ServerPort,
		&identity.PostmasterStart,
	)
	if err != nil {
		t.Fatalf("read PostgreSQL integration identity: %v", err)
	}
	return identity
}

func assertEventingRolesAndPrivileges(t *testing.T, ctx context.Context, runtimePool, systemPool *pgxpool.Pool) {
	t.Helper()
	var runtimeFlags bool
	err := runtimePool.QueryRow(ctx, `
		SELECT NOT role.rolsuper
		   AND NOT role.rolbypassrls
		   AND NOT role.rolcreatedb
		   AND NOT role.rolcreaterole
		   AND NOT pg_has_role('bible_runtime', 'bible_system', 'USAGE')
		   AND has_schema_privilege('bible_runtime', 'public', 'USAGE')
		   AND NOT has_schema_privilege('bible_runtime', 'public', 'CREATE')
		   AND has_column_privilege('bible_runtime', 'public.platform_event_outbox', 'event_id', 'INSERT')
		   AND has_column_privilege('bible_runtime', 'public.platform_event_outbox_targets', 'consumer_name', 'INSERT')
		   AND has_column_privilege('bible_runtime', 'public.platform_event_aggregate_sequences', 'aggregate_type', 'SELECT')
		   AND has_column_privilege('bible_runtime', 'public.platform_event_aggregate_sequences', 'aggregate_id', 'SELECT')
		   AND has_column_privilege('bible_runtime', 'public.platform_event_aggregate_sequences', 'last_sequence', 'SELECT')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_aggregate_sequences', 'SELECT')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_outbox', 'SELECT')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_outbox_targets', 'SELECT')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_deliveries', 'SELECT')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_inbox', 'SELECT')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_deliveries', 'INSERT')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_deliveries', 'UPDATE')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_inbox', 'INSERT')
		   AND NOT has_table_privilege('bible_runtime', 'public.platform_event_inbox', 'UPDATE')
		   AND NOT has_table_privilege('bible_runtime', 'public.schema_migrations', 'SELECT')
		FROM pg_roles AS role
		WHERE role.rolname = 'bible_runtime' AND role.rolname = current_user
	`).Scan(&runtimeFlags)
	if err != nil || !runtimeFlags {
		t.Fatalf("bible_runtime role or least-privilege grants invalid: flags=%v err=%v", runtimeFlags, err)
	}

	var systemFlags bool
	err = systemPool.QueryRow(ctx, `
		SELECT NOT role.rolsuper
		   AND role.rolbypassrls
		   AND role.rolinherit
		   AND pg_has_role('bible_system', 'bible_runtime', 'USAGE')
		   AND NOT pg_has_role('bible_runtime', 'bible_system', 'USAGE')
		   AND has_table_privilege('bible_system', 'public.platform_event_outbox', 'SELECT')
		   AND has_table_privilege('bible_system', 'public.platform_event_outbox_targets', 'SELECT')
		   AND has_table_privilege('bible_system', 'public.platform_event_deliveries', 'SELECT')
		   AND has_table_privilege('bible_system', 'public.platform_event_deliveries', 'INSERT')
		   AND has_table_privilege('bible_system', 'public.platform_event_deliveries', 'UPDATE')
		   AND has_table_privilege('bible_system', 'public.platform_event_inbox', 'SELECT')
		   AND has_table_privilege('bible_system', 'public.platform_event_inbox', 'INSERT')
		   AND has_table_privilege('bible_system', 'public.platform_event_inbox', 'UPDATE')
		   AND NOT has_table_privilege('bible_system', 'public.platform_event_outbox', 'UPDATE')
		   AND NOT has_table_privilege('bible_system', 'public.platform_event_outbox_targets', 'UPDATE')
		   AND NOT has_table_privilege('bible_system', 'public.platform_event_deliveries', 'DELETE')
		   AND NOT has_table_privilege('bible_system', 'public.platform_event_inbox', 'DELETE')
		   AND NOT has_table_privilege('bible_system', 'public.schema_migrations', 'SELECT')
		FROM pg_roles AS role
		WHERE role.rolname = 'bible_system' AND role.rolname = current_user
	`).Scan(&systemFlags)
	if err != nil || !systemFlags {
		t.Fatalf("bible_system role or service grants invalid: flags=%v err=%v", systemFlags, err)
	}

	for _, statement := range []string{
		"SELECT event_id FROM public.platform_event_outbox LIMIT 0",
		"SELECT event_id FROM public.platform_event_outbox_targets LIMIT 0",
		"SELECT event_id FROM public.platform_event_deliveries LIMIT 0",
		"SELECT event_id FROM public.platform_event_inbox LIMIT 0",
		"UPDATE public.platform_event_deliveries SET updated_at = updated_at WHERE FALSE",
		"UPDATE public.platform_event_inbox SET created_at = created_at WHERE FALSE",
	} {
		expectEventingPermissionDenied(t, ctx, runtimePool, statement)
	}
	for _, statement := range []string{
		"UPDATE public.platform_event_outbox SET created_at = created_at WHERE FALSE",
		"UPDATE public.platform_event_outbox_targets SET created_at = created_at WHERE FALSE",
		"DELETE FROM public.platform_event_deliveries WHERE FALSE",
		"DELETE FROM public.platform_event_inbox WHERE FALSE",
		"CREATE TABLE public.platform_eventing_forbidden_ddl (id integer)",
	} {
		expectEventingPermissionDenied(t, ctx, systemPool, statement)
	}
}

func expectEventingPermissionDenied(t *testing.T, ctx context.Context, pool *pgxpool.Pool, statement string) {
	t.Helper()
	_, err := pool.Exec(ctx, statement)
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Code != "42501" {
		t.Fatalf("statement %q error = %v, want PostgreSQL permission_denied (42501)", statement, err)
	}
}

func makeDeliveryImmediatelyAvailable(t *testing.T, ctx context.Context, systemPool *pgxpool.Pool, eventID, consumer string) {
	t.Helper()
	tag, err := systemPool.Exec(ctx, `
		UPDATE public.platform_event_deliveries
		SET available_at = clock_timestamp() - interval '1 second'
		WHERE event_id = $1::uuid AND consumer_name = $2 AND status = 'retry'
	`, eventID, consumer)
	if err != nil {
		t.Fatalf("make retry delivery immediately available: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("make retry delivery immediately available affected %d rows, want 1", tag.RowsAffected())
	}
}

func expireEventLease(t *testing.T, ctx context.Context, systemPool *pgxpool.Pool, eventID, consumer string) {
	t.Helper()
	tag, err := systemPool.Exec(ctx, `
		UPDATE public.platform_event_deliveries
		SET lease_until = clock_timestamp() - interval '1 second'
		WHERE event_id = $1::uuid AND consumer_name = $2 AND status = 'leased'
	`, eventID, consumer)
	if err != nil {
		t.Fatalf("expire event delivery lease: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("expire event delivery lease affected %d rows, want 1", tag.RowsAffected())
	}
}

func eventingID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic(fmt.Sprintf("generate integration-test ID: %v", err))
	}
	return hex.EncodeToString(value[:])
}

// transientFirstClaimStore injects one deterministic connection failure before
// delegating all later operations to the real PostgreSQL delivery store.
type transientFirstClaimStore struct {
	eventing.DeliveryStore
	failed atomic.Bool
}

func (s *transientFirstClaimStore) Claim(
	ctx context.Context,
	consumerName, workerID string,
	limit int,
	leaseDuration time.Duration,
	maxAttempts int,
) ([]eventing.Delivery, error) {
	if s.failed.CompareAndSwap(false, true) {
		return nil, transientTestStoreError{message: "simulated PostgreSQL backend disconnect (SQLSTATE 57P01)"}
	}
	return s.DeliveryStore.Claim(ctx, consumerName, workerID, limit, leaseDuration, maxAttempts)
}

type transientTestStoreError struct {
	message string
}

func (e transientTestStoreError) Error() string   { return e.message }
func (e transientTestStoreError) Retryable() bool { return true }

func waitForEventingDeliveryStatus(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	eventID, consumerName, expectedStatus string,
) {
	t.Helper()
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status string
		if err := pool.QueryRow(ctx, `
			SELECT status
			FROM public.platform_event_deliveries
			WHERE event_id = $1::uuid AND consumer_name = $2
		`, eventID, consumerName).Scan(&status); err != nil {
			t.Fatalf("wait for event delivery status: %v", err)
		}
		if status == expectedStatus {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("delivery %s/%s status = %s, want %s: %v",
				eventID, consumerName, status, expectedStatus, ctx.Err())
		case <-ticker.C:
		}
	}
}
