package httpserver

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/redis/go-redis/v9"
)

func TestRedisMiniAppSessionStoreConsumesInitDataOnceAndStoresOnlyDigest(t *testing.T) {
	client := integrationRedisClient(t)
	store := NewRedisMiniAppSessionStore(client)
	const botToken = "miniapp-session-test-token"
	userID := time.Now().UnixNano()
	userJSON := fmt.Sprintf(`{"id":%d,"first_name":"Тест","username":"miniapp_test"}`, userID)
	initData := makeMiniAppInitData(botToken, userJSON, time.Now().UTC())
	user, err := validateTelegramWebAppInitData(initData, botToken, time.Now())
	if err != nil {
		t.Fatalf("validate Telegram initData: %v", err)
	}
	token, expiresAt, err := store.CreateFromInitData(context.Background(), user, initData)
	if err != nil {
		t.Fatalf("CreateFromInitData(): %v", err)
	}
	if token == "" || !expiresAt.After(time.Now()) {
		t.Fatalf("invalid session token/expiry: token length=%d expires=%s", len(token), expiresAt)
	}
	replayDigest, err := miniAppInitDataReplayDigest(initData)
	if err != nil {
		t.Fatalf("calculate replay digest: %v", err)
	}
	replayTTL, err := client.TTL(context.Background(), miniAppInitDataReplayRedisKey(replayDigest)).Result()
	if err != nil {
		t.Fatalf("read initData replay-marker TTL: %v", err)
	}
	minimumReplayTTL := miniAppMaxInitDataAge + miniAppFutureInitDataSkew
	if replayTTL < minimumReplayTTL {
		t.Fatalf("initData replay-marker TTL = %s, must cover accepted age plus future clock skew (%s)",
			replayTTL, minimumReplayTTL)
	}
	identity, err := store.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatalf("Authenticate(): %v", err)
	}
	if identity.User.ID != user.ID || identity.User.FirstName != user.FirstName ||
		!identity.ExpiresAt.Equal(expiresAt) {
		t.Fatalf("authenticated identity = %+v, want Telegram user %d", identity, user.ID)
	}
	if _, _, err := store.CreateFromInitData(context.Background(), user, initData); !errors.Is(err, ErrMiniAppInitDataReplay) {
		t.Fatalf("replayed initData error = %v, want ErrMiniAppInitDataReplay", err)
	}
	parts := strings.Split(initData, "&")
	for left, right := 0, len(parts)-1; left < right; left, right = left+1, right-1 {
		parts[left], parts[right] = parts[right], parts[left]
	}
	reorderedInitData := strings.Join(parts, "&")
	if reorderedInitData == initData {
		t.Fatal("test initData unexpectedly has fewer than two parameters")
	}
	if _, _, err := store.CreateFromInitData(context.Background(), user, reorderedInitData); !errors.Is(err, ErrMiniAppInitDataReplay) {
		t.Fatalf("reordered signed initData error = %v, want ErrMiniAppInitDataReplay", err)
	}
	stored, err := client.Get(context.Background(), miniAppSessionRedisKey(auth.HashToken(token))).Result()
	if err != nil {
		t.Fatalf("read stored session record: %v", err)
	}
	if strings.Contains(stored, token) || strings.Contains(stored, initData) {
		t.Fatal("Redis session record contains raw session token or Telegram initData")
	}
	if err := store.Revoke(context.Background(), token); err != nil {
		t.Fatalf("Revoke(): %v", err)
	}
	if _, err := store.Authenticate(context.Background(), token); !errors.Is(err, ErrInvalidMiniAppSession) {
		t.Fatalf("Authenticate() after revoke error = %v, want invalid session", err)
	}
}

func TestRedisMiniAppSessionStoreAllowsOnlyOneConcurrentInitDataExchange(t *testing.T) {
	client := integrationRedisClient(t)
	store := NewRedisMiniAppSessionStore(client)
	const botToken = "miniapp-concurrent-session-test-token"
	now := time.Now().UTC()
	userID := now.UnixNano()
	userJSON := fmt.Sprintf("{\"id\":%d,\"first_name\":\"Тест\",\"username\":\"miniapp_parallel_test\"}", userID)
	initData := makeMiniAppInitData(botToken, userJSON, now)
	user, err := validateTelegramWebAppInitData(initData, botToken, now)
	if err != nil {
		t.Fatalf("validate Telegram initData: %v", err)
	}

	const contenders = 32
	type exchangeResult struct {
		token string
		err   error
	}
	start := make(chan struct{})
	results := make(chan exchangeResult, contenders)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for i := 0; i < contenders; i++ {
		go func() {
			<-start
			token, _, err := store.CreateFromInitData(ctx, user, initData)
			results <- exchangeResult{token: token, err: err}
		}()
	}
	close(start)

	successes := 0
	replays := 0
	for i := 0; i < contenders; i++ {
		result := <-results
		switch {
		case result.err == nil:
			if result.token == "" {
				t.Fatal("successful session exchange returned an empty token")
			}
			successes++
		case errors.Is(result.err, ErrMiniAppInitDataReplay):
			replays++
		default:
			t.Fatalf("concurrent CreateFromInitData() returned unexpected error: %v", result.err)
		}
	}

	if successes != 1 || replays != contenders-1 {
		t.Fatalf("concurrent exchanges: successes=%d replays=%d, want exactly 1 success and %d replays",
			successes, replays, contenders-1)
	}
}

func TestRedisMiniAppSessionStoreFailsClosedWhenRedisUnavailable(t *testing.T) {
	client := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", DialTimeout: 40 * time.Millisecond,
		ReadTimeout: 40 * time.Millisecond, WriteTimeout: 40 * time.Millisecond,
		MaxRetries: -1,
	})
	defer client.Close()
	store := NewRedisMiniAppSessionStore(client)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	initData := "auth_date=1790000000&hash=" + strings.Repeat("a", 64)
	if _, _, err := store.CreateFromInitData(ctx, telegramWebAppUser{ID: 1}, initData); err == nil {
		t.Fatal("session creation unexpectedly succeeded while Redis was unavailable")
	}
	if _, err := store.Authenticate(ctx, strings.Repeat("A", 43)); err == nil {
		t.Fatal("session authentication unexpectedly succeeded while Redis was unavailable")
	}
}

func TestRedisMiniAppSessionStoreRevokesEverySessionForTelegramUser(t *testing.T) {
	client := integrationRedisClient(t)
	store := NewRedisMiniAppSessionStore(client)
	const botToken = "miniapp-revoke-all-test-token"
	now := time.Now().UTC()
	userID := now.UnixNano()
	userJSON := fmt.Sprintf(`{"id":%d,"first_name":"Privacy test"}`, userID)

	firstInitData := makeMiniAppInitData(botToken, userJSON, now)
	secondInitData := makeMiniAppInitData(botToken, userJSON, now.Add(time.Second))
	user, err := validateTelegramWebAppInitData(firstInitData, botToken, now)
	if err != nil {
		t.Fatalf("validate first signed Telegram identity: %v", err)
	}
	firstToken, _, err := store.CreateFromInitData(context.Background(), user, firstInitData)
	if err != nil {
		t.Fatalf("create first session: %v", err)
	}
	secondToken, _, err := store.CreateFromInitData(context.Background(), user, secondInitData)
	if err != nil {
		t.Fatalf("create second session: %v", err)
	}

	if err := store.RevokeAllForTelegramUser(context.Background(), userID); err != nil {
		t.Fatalf("RevokeAllForTelegramUser(): %v", err)
	}
	for name, token := range map[string]string{"first": firstToken, "second": secondToken} {
		if _, err := store.Authenticate(context.Background(), token); !errors.Is(err, ErrInvalidMiniAppSession) {
			t.Errorf("%s session after account deletion error = %v, want invalid session", name, err)
		}
	}
	indexKey := miniAppUserSessionsRedisKey(userID)
	if count, err := client.Exists(context.Background(), indexKey).Result(); err != nil || count != 0 {
		t.Fatalf("account session index remains after bulk revoke: exists=%d err=%v", count, err)
	}
}


func TestRedisMiniAppSessionStoreRejectsLegacyUnindexedSessionKeys(t *testing.T) {
	client := integrationRedisClient(t)
	store := NewRedisMiniAppSessionStore(client)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	token, digest, err := auth.NewSessionToken()
	if err != nil {
		t.Fatalf("create a legacy session token: %v", err)
	}
	payload, err := json.Marshal(miniAppSessionPayload{
		User:      telegramWebAppUser{ID: time.Now().UnixNano(), FirstName: "Legacy session"},
		ExpiresAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("encode legacy session payload: %v", err)
	}
	legacyKey := "miniapp-session:{sessions}:" + hex.EncodeToString(digest[:])
	if err := client.Set(ctx, legacyKey, payload, time.Hour).Err(); err != nil {
		t.Fatalf("store an unindexed legacy session: %v", err)
	}
	if _, err := store.Authenticate(ctx, token); !errors.Is(err, ErrInvalidMiniAppSession) {
		t.Fatalf("legacy session must be invalid after namespace rotation: %v", err)
	}
}
