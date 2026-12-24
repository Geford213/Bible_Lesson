package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AnswerAttemptProcessingStore is a trusted worker adapter. The supplied pool
// must authenticate as bible_system; it is deliberately not exposed by the
// student persistence port or learner-facing API.
type AnswerAttemptProcessingStore struct {
	systemPool *pgxpool.Pool
}

func NewAnswerAttemptProcessingStore(systemPool *pgxpool.Pool) *AnswerAttemptProcessingStore {
	return &AnswerAttemptProcessingStore{systemPool: systemPool}
}

var _ ports.AnswerAttemptProcessingStore = (*AnswerAttemptProcessingStore)(nil)

func (store *AnswerAttemptProcessingStore) MarkAttemptRunning(ctx context.Context, attemptID int64) error {
	if store == nil || store.systemPool == nil {
		return ErrDatabaseUnavailable
	}
	if attemptID <= 0 {
		return domain.ErrInvalidIdentifier
	}
	tag, err := store.systemPool.Exec(ctx, `
		UPDATE answer_attempts
		SET processing_status = 'running'
		WHERE id = $1 AND processing_status = 'pending'
	`, attemptID)
	if err != nil {
		return mapLearningPostgresError("mark answer attempt running", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	return store.checkAttemptState(ctx, attemptID)
}

func (store *AnswerAttemptProcessingStore) CompleteEvaluation(
	ctx context.Context,
	params domain.EvaluationParams,
) error {
	if store == nil || store.systemPool == nil {
		return ErrDatabaseUnavailable
	}
	if params.AttemptID <= 0 || !validLearningEvaluationResult(params.Result) ||
		strings.TrimSpace(params.Provider) == "" || strings.TrimSpace(params.Model) == "" ||
		params.Duration < 0 {
		return domain.ErrInvalidInput
	}
	durationMS := params.Duration.Milliseconds()
	if durationMS > int64(^uint32(0)>>1) {
		return domain.ErrInvalidInput
	}
	missing := params.MissingPoints
	if missing == nil {
		missing = []string{}
	}
	missingJSON, err := json.Marshal(missing)
	if err != nil {
		return fmt.Errorf("encode answer attempt missing points: %w", err)
	}
	tag, err := store.systemPool.Exec(ctx, `
		UPDATE answer_attempts
		SET processing_status = 'completed',
		    evaluation_result = $2,
		    explanation = $3,
		    missing_points = $4::jsonb,
		    provider = $5,
		    model = $6,
		    duration_ms = $7,
		    completed_at = now()
		WHERE id = $1 AND processing_status IN ('pending', 'running')
	`, params.AttemptID, params.Result, params.Explanation, string(missingJSON),
		strings.TrimSpace(params.Provider), strings.TrimSpace(params.Model), int32(durationMS))
	if err != nil {
		return mapLearningPostgresError("complete answer attempt evaluation", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	return store.checkAttemptState(ctx, params.AttemptID)
}

func (store *AnswerAttemptProcessingStore) FailAttempt(
	ctx context.Context,
	params domain.AttemptFailureParams,
) error {
	if store == nil || store.systemPool == nil {
		return ErrDatabaseUnavailable
	}
	if params.AttemptID <= 0 || strings.TrimSpace(params.Provider) == "" ||
		strings.TrimSpace(params.Model) == "" || strings.TrimSpace(params.ErrorCode) == "" ||
		params.Duration < 0 {
		return domain.ErrInvalidInput
	}
	durationMS := params.Duration.Milliseconds()
	if durationMS > int64(^uint32(0)>>1) {
		return domain.ErrInvalidInput
	}
	tag, err := store.systemPool.Exec(ctx, `
		UPDATE answer_attempts
		SET processing_status = 'failed',
		    provider = $2,
		    model = $3,
		    duration_ms = $4,
		    error_code = $5,
		    completed_at = now()
		WHERE id = $1 AND processing_status IN ('pending', 'running')
	`, params.AttemptID, strings.TrimSpace(params.Provider), strings.TrimSpace(params.Model),
		int32(durationMS), strings.TrimSpace(params.ErrorCode))
	if err != nil {
		return mapLearningPostgresError("fail answer attempt processing", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	return store.checkAttemptState(ctx, params.AttemptID)
}

func (store *AnswerAttemptProcessingStore) checkAttemptState(ctx context.Context, attemptID int64) error {
	var status string
	err := store.systemPool.QueryRow(ctx,
		"SELECT processing_status FROM answer_attempts WHERE id = $1", attemptID,
	).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return mapLearningPostgresError("read answer attempt processing state", err)
	}
	return domain.ErrInvalidState
}

func validLearningEvaluationResult(value string) bool {
	switch value {
	case "correct", "partial", "incorrect", "ambiguous", "uncertain":
		return true
	default:
		return false
	}
}
