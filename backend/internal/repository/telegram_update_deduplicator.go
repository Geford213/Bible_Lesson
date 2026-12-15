package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrTelegramUpdateClaimLost = errors.New("telegram update processing claim was lost")

// TelegramUpdateDeduplicator persists update processing state across bot restarts.
// Active claims have a bounded lease so a crashed worker cannot block redelivery forever.
type TelegramUpdateDeduplicator struct {
	pool        *pgxpool.Pool
	cleanupMu   sync.Mutex
	lastCleanup time.Time
}

func NewTelegramUpdateDeduplicator(pool *pgxpool.Pool) *TelegramUpdateDeduplicator {
	return &TelegramUpdateDeduplicator{pool: pool}
}

// ClaimUpdate atomically claims an unseen update, reports completed duplicates,
// or reports that another worker currently owns a non-expired claim.
func (r *TelegramUpdateDeduplicator) ClaimUpdate(
	ctx context.Context,
	updateID int64,
) (token string, claimed bool, processed bool, err error) {
	if r == nil || r.pool == nil {
		return "", false, false, errors.New("telegram update repository is not configured")
	}
	if updateID <= 0 {
		return "", false, false, fmt.Errorf("telegram update ID must be positive")
	}
	if err := r.pruneExpired(ctx); err != nil {
		return "", false, false, err
	}
	token, err = newTelegramUpdateClaimToken()
	if err != nil {
		return "", false, false, fmt.Errorf("generate telegram update claim token: %w", err)
	}

	var storedToken string
	err = r.pool.QueryRow(ctx, `
		INSERT INTO telegram_update_receipts (update_id, processing_token, lease_until)
		VALUES ($1, $2::uuid, now() + interval '5 minutes')
		ON CONFLICT (update_id) DO UPDATE
		SET processing_token = EXCLUDED.processing_token,
		    lease_until = EXCLUDED.lease_until
		WHERE telegram_update_receipts.processed_at IS NULL
		  AND (
		      telegram_update_receipts.processing_token IS NULL
		      OR telegram_update_receipts.lease_until <= now()
		  )
		RETURNING processing_token::text
	`, updateID, token).Scan(&storedToken)
	if err == nil {
		return storedToken, true, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, false, fmt.Errorf("claim telegram update %d: %w", updateID, err)
	}

	err = r.pool.QueryRow(ctx, `
		SELECT processed_at IS NOT NULL
		FROM telegram_update_receipts
		WHERE update_id = $1
	`, updateID).Scan(&processed)
	if err != nil {
		return "", false, false, fmt.Errorf("read telegram update receipt %d: %w", updateID, err)
	}
	return "", false, processed, nil
}

// MarkUpdateProcessed commits the receipt only after the business handler succeeds.
func (r *TelegramUpdateDeduplicator) MarkUpdateProcessed(ctx context.Context, updateID int64, token string) error {
	if r == nil || r.pool == nil {
		return errors.New("telegram update repository is not configured")
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE telegram_update_receipts
		SET processed_at = now(),
		    processing_token = NULL,
		    lease_until = NULL
		WHERE update_id = $1
		  AND processing_token = $2::uuid
		  AND processed_at IS NULL
	`, updateID, token)
	if err != nil {
		return fmt.Errorf("mark telegram update %d processed: %w", updateID, err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: update_id=%d", ErrTelegramUpdateClaimLost, updateID)
	}
	return nil
}

// ReleaseUpdateClaim makes a failed update immediately retryable. The token
// condition prevents an expired worker from releasing a newer worker's claim.
func (r *TelegramUpdateDeduplicator) ReleaseUpdateClaim(ctx context.Context, updateID int64, token string) error {
	if r == nil || r.pool == nil {
		return errors.New("telegram update repository is not configured")
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE telegram_update_receipts
		SET processing_token = NULL,
		    lease_until = NULL
		WHERE update_id = $1
		  AND processing_token = $2::uuid
		  AND processed_at IS NULL
	`, updateID, token)
	if err != nil {
		return fmt.Errorf("release telegram update claim %d: %w", updateID, err)
	}
	return nil
}

func newTelegramUpdateClaimToken() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x",
		value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}


// pruneExpired removes old completed receipts. Telegram can reset update_id after
// a sufficiently long period without updates; retaining receipts forever could
// incorrectly suppress a new event after that reset. The 48-hour retention is
// longer than Telegram's maximum 24-hour update retention.
func (r *TelegramUpdateDeduplicator) pruneExpired(ctx context.Context) error {
	r.cleanupMu.Lock()
	defer r.cleanupMu.Unlock()

	if time.Since(r.lastCleanup) < time.Hour {
		return nil
	}
	if _, err := r.pool.Exec(ctx, `
		DELETE FROM telegram_update_receipts
		WHERE processed_at < now() - interval '48 hours'
	`); err != nil {
		return fmt.Errorf("prune telegram update receipts: %w", err)
	}
	r.lastCleanup = time.Now()
	return nil
}
