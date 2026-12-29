package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
)

var ErrTelegramUpdateClaimLost = errors.New("telegram update processing claim was lost")

// TelegramUpdateReceiptRepository owns durable update de-duplication for both bots.
// Each bot has an independent (bot_key, update_id) namespace and a five-minute lease.
type TelegramUpdateReceiptRepository struct {
	pool DatabaseExecutor
	mu sync.Mutex
	lastCleanup time.Time
}

func NewTelegramUpdateReceiptRepository(pool DatabaseExecutor) *TelegramUpdateReceiptRepository {
	return &TelegramUpdateReceiptRepository{pool: pool}
}

func validTelegramBotKey(botKey string) bool {
	switch strings.TrimSpace(botKey) {
	case "learning", "notifications":
		return true
	default:
		return false
	}
}

func newReceiptClaimToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16]), nil
}

// ClaimUpdate claims a new/expired receipt, or reports an already completed or
// currently leased update. A random UUID is required to complete or release it.
func (r *TelegramUpdateReceiptRepository) ClaimUpdate(ctx context.Context, botKey string, updateID int64) (token string, claimed, processed bool, err error) {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil || !validTelegramBotKey(botKey) || updateID <= 0 {
		return "", false, false, models.ErrInvalidInput
	}
	if err := r.pruneExpired(ctx); err != nil {
		return "", false, false, err
	}
	token, err = newReceiptClaimToken()
	if err != nil {
		return "", false, false, fmt.Errorf("generate Telegram update claim token: %w", err)
	}
	var stored string
	err = r.pool.QueryRow(ctx, `
		INSERT INTO "user".telegram_update_receipts (bot_key, update_id, processing_token, lease_until)
		VALUES ($1, $2, $3::uuid, now() + interval '5 minutes')
		ON CONFLICT (bot_key, update_id) DO UPDATE
		SET processing_token = EXCLUDED.processing_token,
		    lease_until = EXCLUDED.lease_until
		WHERE "user".telegram_update_receipts.processed_at IS NULL
		  AND (
		      "user".telegram_update_receipts.processing_token IS NULL
		      OR "user".telegram_update_receipts.lease_until <= now()
		  )
		RETURNING processing_token::text
	`, botKey, updateID, token).Scan(&stored)
	if err == nil {
		return stored, true, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, false, mapDatabaseError("claim Telegram update receipt", err)
	}
	err = r.pool.QueryRow(ctx, `
		SELECT processed_at IS NOT NULL
		FROM "user".telegram_update_receipts
		WHERE bot_key = $1 AND update_id = $2
	`, botKey, updateID).Scan(&processed)
	if err != nil {
		return "", false, false, mapDatabaseError("read Telegram update receipt", err)
	}
	return "", false, processed, nil
}

func (r *TelegramUpdateReceiptRepository) MarkUpdateProcessed(ctx context.Context, botKey string, updateID int64, token string) error {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil || !validTelegramBotKey(botKey) || updateID <= 0 || strings.TrimSpace(token) == "" {
		return models.ErrInvalidInput
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user".telegram_update_receipts
		SET processed_at = now(), processing_token = NULL, lease_until = NULL
		WHERE bot_key = $1 AND update_id = $2
		  AND processing_token = $3::uuid AND processed_at IS NULL
	`, botKey, updateID, token)
	if err != nil {
		return mapDatabaseError("mark Telegram update receipt processed", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: %w: bot_key=%s update_id=%d", models.ErrConflict, ErrTelegramUpdateClaimLost, botKey, updateID)
	}
	return nil
}

func (r *TelegramUpdateReceiptRepository) ReleaseUpdateClaim(ctx context.Context, botKey string, updateID int64, token string) error {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil || !validTelegramBotKey(botKey) || updateID <= 0 || strings.TrimSpace(token) == "" {
		return models.ErrInvalidInput
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user".telegram_update_receipts
		SET processing_token = NULL, lease_until = NULL
		WHERE bot_key = $1 AND update_id = $2
		  AND processing_token = $3::uuid AND processed_at IS NULL
	`, botKey, updateID, token)
	if err != nil {
		return mapDatabaseError("release Telegram update receipt claim", err)
	}
	if tag.RowsAffected() != 1 {
		return models.ErrConflict
	}
	return nil
}

func (r *TelegramUpdateReceiptRepository) pruneExpired(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.lastCleanup) < time.Hour {
		return nil
	}
	if _, err := r.pool.Exec(ctx, `SELECT "user".prune_telegram_update_receipts()`); err != nil {
		return mapDatabaseError("prune expired Telegram update receipts", err)
	}
	r.lastCleanup = time.Now()
	return nil
}
