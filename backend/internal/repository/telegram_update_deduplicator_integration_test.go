package repository

import (
	"context"
	"testing"
	"time"
)

func TestTelegramUpdateReceiptsAreAtomicAndIdempotentForRuntimeRole(t *testing.T) {
	adminPool := roleRegressionPool(t, "TEST_DATABASE_URL")
	runtimePool := roleRegressionPool(t, "RUNTIME_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	updateID := time.Now().UnixNano()
	staleUpdateID := updateID + 1
	for _, id := range []int64{updateID, staleUpdateID} {
		if _, err := adminPool.Exec(ctx, "DELETE FROM telegram_update_receipts WHERE update_id = $1", id); err != nil {
			t.Fatalf("clear test receipt %d: %v", id, err)
		}
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = adminPool.Exec(cleanupCtx,
			"DELETE FROM telegram_update_receipts WHERE update_id = $1 OR update_id = $2",
			updateID, staleUpdateID,
		)
	})

	var hasDeletePrivilege, hasPrunePrivilege bool
	if err := runtimePool.QueryRow(ctx, `
		SELECT
		    has_table_privilege(current_user, 'public.telegram_update_receipts', 'DELETE'),
		    has_function_privilege(current_user, 'public.prune_telegram_update_receipts()', 'EXECUTE')
	`).Scan(&hasDeletePrivilege, &hasPrunePrivilege); err != nil {
		t.Fatalf("inspect runtime receipt privileges: %v", err)
	}
	if hasDeletePrivilege {
		t.Fatal("runtime role must not have direct DELETE privilege on Telegram receipts")
	}
	if !hasPrunePrivilege {
		t.Fatal("runtime role must be able to execute the narrow receipt cleanup function")
	}

	repo := NewTelegramUpdateDeduplicator(runtimePool)
	token, claimed, processed, err := repo.ClaimUpdate(ctx, updateID)
	if err != nil || !claimed || processed || token == "" {
		t.Fatalf("first claim = (%q, %v, %v, %v), want a new active claim", token, claimed, processed, err)
	}

	_, claimed, processed, err = repo.ClaimUpdate(ctx, updateID)
	if err != nil || claimed || processed {
		t.Fatalf("concurrent duplicate claim = (claimed %v, processed %v, err %v), want busy and unprocessed", claimed, processed, err)
	}

	if err := repo.MarkUpdateProcessed(ctx, updateID, token); err != nil {
		t.Fatalf("mark update processed: %v", err)
	}
	_, claimed, processed, err = repo.ClaimUpdate(ctx, updateID)
	if err != nil || claimed || !processed {
		t.Fatalf("completed duplicate = (claimed %v, processed %v, err %v), want processed", claimed, processed, err)
	}

	// Simulate an update_id from a previous polling epoch. The first claim by a
	// fresh repository instance should prune the old receipt before claiming.
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO telegram_update_receipts (update_id, processed_at)
		VALUES ($1, now() - interval '49 hours')
	`, staleUpdateID); err != nil {
		t.Fatalf("insert expired receipt: %v", err)
	}
	cleanupRepo := NewTelegramUpdateDeduplicator(runtimePool)
	newID := updateID + 2
	newToken, newClaimed, newProcessed, err := cleanupRepo.ClaimUpdate(ctx, newID)
	if err != nil || !newClaimed || newProcessed || newToken == "" {
		t.Fatalf("claim after pruning = (%q, %v, %v, %v)", newToken, newClaimed, newProcessed, err)
	}
	if err := cleanupRepo.ReleaseUpdateClaim(ctx, newID, newToken); err != nil {
		t.Fatalf("release cleanup trigger claim: %v", err)
	}

	var staleExists bool
	if err := adminPool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM telegram_update_receipts WHERE update_id = $1
		)
	`, staleUpdateID).Scan(&staleExists); err != nil {
		t.Fatalf("inspect stale receipt: %v", err)
	}
	if staleExists {
		t.Fatalf("processed receipt older than 48 hours was not pruned: update_id=%d", staleUpdateID)
	}
}


func TestTelegramUpdateReceiptsAreIsolatedBetweenBots(t *testing.T) {
	adminPool := roleRegressionPool(t, "TEST_DATABASE_URL")
	runtimePool := roleRegressionPool(t, "RUNTIME_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	updateID := time.Now().UnixNano()
	if _, err := adminPool.Exec(ctx, "DELETE FROM telegram_update_receipts WHERE update_id = $1", updateID); err != nil {
		t.Fatalf("clear test receipts: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = adminPool.Exec(cleanupCtx, "DELETE FROM telegram_update_receipts WHERE update_id = $1", updateID)
	})

	learning := NewTelegramUpdateDeduplicator(runtimePool)
	notifications := NewTelegramUpdateDeduplicatorForBot(runtimePool, "notifications")

	learningToken, claimed, processed, err := learning.ClaimUpdate(ctx, updateID)
	if err != nil || !claimed || processed {
		t.Fatalf("learning bot claim = (%v, %v, %v)", claimed, processed, err)
	}
	notificationToken, claimed, processed, err := notifications.ClaimUpdate(ctx, updateID)
	if err != nil || !claimed || processed {
		t.Fatalf("notification bot must be able to claim the same update_id: (%v, %v, %v)", claimed, processed, err)
	}
	if err := learning.MarkUpdateProcessed(ctx, updateID, learningToken); err != nil {
		t.Fatalf("mark learning update processed: %v", err)
	}
	_, claimed, processed, err = learning.ClaimUpdate(ctx, updateID)
	if err != nil || claimed || !processed {
		t.Fatalf("learning duplicate = (%v, %v, %v), want processed", claimed, processed, err)
	}
	_, claimed, processed, err = notifications.ClaimUpdate(ctx, updateID)
	if err != nil || claimed || processed {
		t.Fatalf("notification update must remain independent while in flight: (%v, %v, %v)", claimed, processed, err)
	}
	if err := notifications.MarkUpdateProcessed(ctx, updateID, notificationToken); err != nil {
		t.Fatalf("mark notification update processed: %v", err)
	}
	_, claimed, processed, err = notifications.ClaimUpdate(ctx, updateID)
	if err != nil || claimed || !processed {
		t.Fatalf("notification duplicate = (%v, %v, %v), want processed", claimed, processed, err)
	}
}
