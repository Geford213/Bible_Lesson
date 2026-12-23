package redisadapter

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	"github.com/redis/go-redis/v9"
)

const (
	miniAppSessionTTL     = 12 * time.Hour
	miniAppReplayTTL      = 10*time.Minute + time.Minute + time.Second
	redisOperationTimeout = 2 * time.Second
)

var (
	errMiniAppSessionStoreUnavailable = errors.New("Mini App session store is not configured")

	createMiniAppSessionScript = redis.NewScript(`
if redis.call('SET', KEYS[1], '1', 'PX', ARGV[1], 'NX') == false then
  return 0
end
redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[3])
redis.call('SADD', KEYS[3], KEYS[2])
redis.call('PEXPIRE', KEYS[3], ARGV[3])
return 1
`)

	revokeAllMiniAppSessionsScript = redis.NewScript(`
local session_keys = redis.call('SMEMBERS', KEYS[1])
for _, session_key in ipairs(session_keys) do
  redis.call('DEL', session_key)
end
redis.call('DEL', KEYS[1])
return #session_keys
`)
)

type sessionPayload struct {
	User      domain.TelegramUser `json:"user"`
	ExpiresAt time.Time           `json:"expires_at"`
}

// MiniAppSessions implements the Identity & Access Redis port while retaining
// the Redis key names and payload shape used by existing Mini App cookies.
type MiniAppSessions struct {
	client redis.UniversalClient
	clock  ports.Clock
}

func NewMiniAppSessions(client redis.UniversalClient, clock ports.Clock) *MiniAppSessions {
	return &MiniAppSessions{client: client, clock: clock}
}

var _ ports.MiniAppSessionRepository = (*MiniAppSessions)(nil)

func (s *MiniAppSessions) Create(
	ctx context.Context,
	tokenHash [32]byte,
	replayDigest [32]byte,
	user domain.TelegramUser,
	expiresAt time.Time,
) (domain.StudentSession, error) {
	if s == nil || s.client == nil || s.clock == nil {
		return domain.StudentSession{}, errMiniAppSessionStoreUnavailable
	}
	sessionTTL := expiresAt.Sub(s.clock.Now())
	if !user.ID.Valid() || tokenHash == ([32]byte{}) || replayDigest == ([32]byte{}) ||
		sessionTTL <= 0 || sessionTTL > miniAppSessionTTL {
		return domain.StudentSession{}, domain.ErrInvalidInput
	}

	payload, err := json.Marshal(sessionPayload{User: user, ExpiresAt: expiresAt})
	if err != nil {
		return domain.StudentSession{}, fmt.Errorf("encode Mini App session: %w", err)
	}

	requestCtx, cancel := context.WithTimeout(ctx, redisOperationTimeout)
	defer cancel()
	raw, err := createMiniAppSessionScript.Run(
		requestCtx,
		s.client,
		[]string{
			miniAppInitDataReplayRedisKey(replayDigest),
			miniAppSessionRedisKey(tokenHash),
			miniAppUserSessionsRedisKey(user.ID),
		},
		miniAppReplayTTL.Milliseconds(),
		string(payload),
		sessionTTL.Milliseconds(),
	).Result()
	if err != nil {
		return domain.StudentSession{}, fmt.Errorf("create Mini App session in Redis: %w", err)
	}
	created, ok := raw.(int64)
	if !ok || (created != 0 && created != 1) {
		return domain.StudentSession{}, errors.New("Redis Mini App session store returned malformed result")
	}
	if created == 0 {
		return domain.StudentSession{}, domain.ErrInitDataReplay
	}
	return domain.StudentSession{User: user, ExpiresAt: expiresAt}, nil
}

func (s *MiniAppSessions) GetByTokenHash(
	ctx context.Context,
	tokenHash [32]byte,
) (domain.StudentSession, error) {
	if s == nil || s.client == nil || s.clock == nil {
		return domain.StudentSession{}, errMiniAppSessionStoreUnavailable
	}
	requestCtx, cancel := context.WithTimeout(ctx, redisOperationTimeout)
	defer cancel()
	key := miniAppSessionRedisKey(tokenHash)
	raw, err := s.client.Get(requestCtx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return domain.StudentSession{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StudentSession{}, fmt.Errorf("read Mini App session from Redis: %w", err)
	}

	var payload sessionPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return domain.StudentSession{}, fmt.Errorf("decode Mini App session from Redis: %w", err)
	}
	if !payload.User.ID.Valid() || payload.ExpiresAt.IsZero() || !payload.ExpiresAt.After(s.clock.Now()) {
		_ = s.client.Del(requestCtx, key).Err()
		return domain.StudentSession{}, domain.ErrNotFound
	}
	return domain.StudentSession{User: payload.User, ExpiresAt: payload.ExpiresAt}, nil
}

func (s *MiniAppSessions) RevokeByTokenHash(ctx context.Context, tokenHash [32]byte) error {
	if s == nil || s.client == nil {
		return errMiniAppSessionStoreUnavailable
	}
	requestCtx, cancel := context.WithTimeout(ctx, redisOperationTimeout)
	defer cancel()
	if err := s.client.Del(requestCtx, miniAppSessionRedisKey(tokenHash)).Err(); err != nil {
		return fmt.Errorf("revoke Mini App session in Redis: %w", err)
	}
	return nil
}

func (s *MiniAppSessions) RevokeAllForTelegramUser(
	ctx context.Context,
	telegramID domain.TelegramUserID,
) error {
	if s == nil || s.client == nil {
		return errMiniAppSessionStoreUnavailable
	}
	if !telegramID.Valid() {
		return domain.ErrInvalidInput
	}
	requestCtx, cancel := context.WithTimeout(ctx, redisOperationTimeout)
	defer cancel()
	if err := revokeAllMiniAppSessionsScript.Run(
		requestCtx,
		s.client,
		[]string{miniAppUserSessionsRedisKey(telegramID)},
	).Err(); err != nil {
		return fmt.Errorf("revoke all Mini App sessions for Telegram user: %w", err)
	}
	return nil
}

func miniAppInitDataReplayRedisKey(digest [32]byte) string {
	return "miniapp-initdata-used:{sessions}:" + hex.EncodeToString(digest[:])
}

func miniAppSessionRedisKey(digest [32]byte) string {
	return "miniapp-session:v2:{sessions}:" + hex.EncodeToString(digest[:])
}

func miniAppUserSessionsRedisKey(telegramID domain.TelegramUserID) string {
	return fmt.Sprintf("miniapp-user-sessions:{sessions}:%d", telegramID)
}
