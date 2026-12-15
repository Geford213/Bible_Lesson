package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
)

type fakeUpdateDeduplicator struct {
	mu            sync.Mutex
	processed     map[int64]bool
	inFlight      map[int64]string
	nextToken     int
	claimErr      error
	completeErr   error
	releaseCalls  int
	completeCalls int
}

func newFakeUpdateDeduplicator() *fakeUpdateDeduplicator {
	return &fakeUpdateDeduplicator{
		processed: make(map[int64]bool),
		inFlight:  make(map[int64]string),
	}
}

func (f *fakeUpdateDeduplicator) ClaimUpdate(
	_ context.Context,
	updateID int64,
) (string, bool, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.claimErr != nil {
		return "", false, false, f.claimErr
	}
	if f.processed[updateID] {
		return "", false, true, nil
	}
	if _, exists := f.inFlight[updateID]; exists {
		return "", false, false, nil
	}
	f.nextToken++
	token := fmt.Sprintf("claim-%d", f.nextToken)
	f.inFlight[updateID] = token
	return token, true, false, nil
}

func (f *fakeUpdateDeduplicator) MarkUpdateProcessed(
	_ context.Context,
	updateID int64,
	token string,
) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.completeErr != nil {
		return f.completeErr
	}
	if f.inFlight[updateID] != token {
		return errors.New("claim token mismatch")
	}
	delete(f.inFlight, updateID)
	f.processed[updateID] = true
	f.completeCalls++
	return nil
}

func (f *fakeUpdateDeduplicator) ReleaseUpdateClaim(
	_ context.Context,
	updateID int64,
	token string,
) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inFlight[updateID] == token {
		delete(f.inFlight, updateID)
		f.releaseCalls++
	}
	return nil
}

func newUpdateIdempotencyTestBot(api *fakeAPI, students *fakeStudents) *Bot {
	catalog, learning := fixture()
	bot := NewBot(api, students, catalog, learning, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return bot
}

func TestTelegramUpdateIsDeduplicatedAcrossRedeliveryAndBotRestart(t *testing.T) {
	api := &fakeAPI{}
	students := &fakeStudents{}
	receipts := newFakeUpdateDeduplicator()
	update := testUpdate(12001, "/start", testUser())

	firstBot := newUpdateIdempotencyTestBot(api, students)
	firstBot.SetUpdateDeduplicator(receipts)
	if !firstBot.processUpdate(context.Background(), update) {
		t.Fatal("first delivery should be processed")
	}

	// A new bot instance simulates a restart while reusing durable receipt state.
	restartedBot := newUpdateIdempotencyTestBot(api, students)
	restartedBot.SetUpdateDeduplicator(receipts)
	if !restartedBot.processUpdate(context.Background(), update) {
		t.Fatal("a completed redelivery should be acknowledged")
	}

	api.mu.Lock()
	messageCount := len(api.messages)
	api.mu.Unlock()
	students.mu.Lock()
	studentRegistrationCalls := students.calls
	students.mu.Unlock()
	if messageCount != 1 {
		t.Fatalf("outgoing menu messages = %d, want 1", messageCount)
	}
	if studentRegistrationCalls != 1 {
		t.Fatalf("student registration calls = %d, want 1", studentRegistrationCalls)
	}
	if receipts.completeCalls != 1 {
		t.Fatalf("receipt completion calls = %d, want 1", receipts.completeCalls)
	}
}

func TestTelegramUpdateClaimIsReleasedAfterRetryableHandlerFailure(t *testing.T) {
	api := &fakeAPI{}
	students := &fakeStudents{err: errors.New("temporary database failure")}
	receipts := newFakeUpdateDeduplicator()
	bot := newUpdateIdempotencyTestBot(api, students)
	bot.SetUpdateDeduplicator(receipts)
	update := testUpdate(12002, "/start", testUser())

	if bot.processUpdate(context.Background(), update) {
		t.Fatal("temporary handler failure must keep the update unacknowledged")
	}
	if receipts.releaseCalls != 1 || receipts.completeCalls != 0 {
		t.Fatalf("after failure: release=%d complete=%d, want release=1 complete=0",
			receipts.releaseCalls, receipts.completeCalls)
	}

	students.err = nil
	if !bot.processUpdate(context.Background(), update) {
		t.Fatal("redelivery should succeed after the transient failure is removed")
	}
	if receipts.completeCalls != 1 {
		t.Fatalf("receipt completion calls = %d, want 1", receipts.completeCalls)
	}
	api.mu.Lock()
	messageCount := len(api.messages)
	api.mu.Unlock()
	if messageCount != 2 {
		t.Fatalf("outgoing messages = %d, want 2 (retry notice and menu)", messageCount)
	}

	students.mu.Lock()
	studentCalls := students.calls
	studentCount := len(students.byID)
	students.mu.Unlock()
	if studentCalls != 2 || studentCount != 1 {
		t.Fatalf("after retry: registration calls=%d students=%d, want calls=2 and one student", studentCalls, studentCount)
	}

	// Once the receipt is completed, another redelivery must not repeat either
	// the registration operation or the Telegram UI response.
	if !bot.processUpdate(context.Background(), update) {
		t.Fatal("completed redelivery should be acknowledged")
	}
	api.mu.Lock()
	messageCount = len(api.messages)
	api.mu.Unlock()
	students.mu.Lock()
	studentCalls = students.calls
	students.mu.Unlock()
	if messageCount != 2 || studentCalls != 2 {
		t.Fatalf("completed redelivery repeated side effects: messages=%d registration_calls=%d", messageCount, studentCalls)
	}
}

func TestTelegramUpdateInFlightClaimIsNotAcknowledged(t *testing.T) {
	api := &fakeAPI{}
	students := &fakeStudents{}
	receipts := newFakeUpdateDeduplicator()
	update := testUpdate(12004, "/start", testUser())
	token, claimed, processed, err := receipts.ClaimUpdate(context.Background(), update.UpdateID)
	if err != nil || !claimed || processed {
		t.Fatalf("setup claim = (%q, %v, %v, %v), want an active claim", token, claimed, processed, err)
	}

	bot := newUpdateIdempotencyTestBot(api, students)
	bot.SetUpdateDeduplicator(receipts)
	if bot.processUpdate(context.Background(), update) {
		t.Fatal("update with another active claim must remain unacknowledged")
	}
	students.mu.Lock()
	calls := students.calls
	students.mu.Unlock()
	if calls != 0 {
		t.Fatalf("business handler calls = %d, want 0 while another claim is active", calls)
	}

	if err := receipts.ReleaseUpdateClaim(context.Background(), update.UpdateID, token); err != nil {
		t.Fatal(err)
	}
	if !bot.processUpdate(context.Background(), update) {
		t.Fatal("update should be processed after the active claim is released")
	}
}

func TestTelegramUpdateIsNotRunWhenReceiptStoreFails(t *testing.T) {
	api := &fakeAPI{}
	students := &fakeStudents{}
	receipts := newFakeUpdateDeduplicator()
	receipts.claimErr = errors.New("postgres unavailable")
	bot := newUpdateIdempotencyTestBot(api, students)
	bot.SetUpdateDeduplicator(receipts)

	if bot.processUpdate(context.Background(), testUpdate(12003, "/start", testUser())) {
		t.Fatal("receipt store failure must keep the update unacknowledged")
	}
	students.mu.Lock()
	defer students.mu.Unlock()
	if students.calls != 0 {
		t.Fatalf("student registration calls = %d, want 0", students.calls)
	}
}
