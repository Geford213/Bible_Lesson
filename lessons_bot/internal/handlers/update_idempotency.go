package telegrambot

import (
	"context"
	"log/slog"
	"time"
)

// UpdateDeduplicator stores durable processing claims for Telegram update IDs.
// A completed update is acknowledged without running its business handler again.
type UpdateDeduplicator interface {
	ClaimUpdate(ctx context.Context, updateID int64) (token string, claimed bool, processed bool, err error)
	MarkUpdateProcessed(ctx context.Context, updateID int64, token string) error
	ReleaseUpdateClaim(ctx context.Context, updateID int64, token string) error
}

// SetUpdateDeduplicator enables User Service-backed protection against redelivered
// Telegram updates. Configure it before Run starts polling.
func (b *Bot) SetUpdateDeduplicator(deduplicator UpdateDeduplicator) {
	b.updateDeduplicator = deduplicator
}

// processUpdate wraps business handling with a durable claim. Telegram uses
// at-least-once delivery until the polling offset advances, so the same update
// may reappear after a restart or when a later update in a batch fails.
func (b *Bot) processUpdate(ctx context.Context, update Update) bool {
	if b.updateDeduplicator == nil || update.UpdateID <= 0 {
		return b.processUpdateBusiness(ctx, update)
	}

	token, claimed, processed, err := b.updateDeduplicator.ClaimUpdate(ctx, update.UpdateID)
	if err != nil {
		b.updateLogger().Warn(
			"не удалось получить claim для Telegram update; offset останется без изменений",
			"update_id", update.UpdateID, "error", err,
		)
		return false
	}
	if processed {
		return true
	}
	if !claimed {
		// Another worker/process is handling this update. Do not acknowledge it:
		// the next poll will retry after the current claim is completed or released.
		return false
	}

	if !b.processUpdateBusiness(ctx, update) {
		b.releaseUpdateClaim(update.UpdateID, token)
		return false
	}

	// Receipt persistence is a short durability operation, not part of the
	// business handler deadline. A completed action must still be recorded if
	// the worker context expired immediately after the final business effect.
	writeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err = b.updateDeduplicator.MarkUpdateProcessed(writeCtx, update.UpdateID, token)
	cancel()
	if err != nil {
		b.updateLogger().Error(
			"бизнес-обработка Telegram update завершилась, но receipt не сохранён; update будет повторён",
			"update_id", update.UpdateID, "error", err,
		)
		// This is safe if MarkUpdateProcessed committed but its response was lost:
		// the token no longer matches and the release becomes a no-op.
		b.releaseUpdateClaim(update.UpdateID, token)
		return false
	}
	return true
}

func (b *Bot) releaseUpdateClaim(updateID int64, token string) {
	writeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := b.updateDeduplicator.ReleaseUpdateClaim(writeCtx, updateID, token); err != nil {
		b.updateLogger().Warn(
			"не удалось освободить claim Telegram update",
			"update_id", updateID, "error", err,
		)
	}
}

func (b *Bot) updateLogger() *slog.Logger {
	if b.logger != nil {
		return b.logger
	}
	return slog.Default()
}
