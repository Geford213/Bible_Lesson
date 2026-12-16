package httpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/redis/go-redis/v9"
)

const (
	miniAppSessionCookieName = "miniapp_session"
	miniAppSessionTTL        = 12 * time.Hour
	miniAppInitDataReplayTTL = miniAppMaxInitDataAge + miniAppFutureInitDataSkew + time.Second
)

var (
	ErrMiniAppInitDataReplay = errors.New("Telegram Mini App initData has already been exchanged")
	ErrInvalidMiniAppSession = errors.New("invalid Mini App session")
)

type MiniAppSessionIdentity struct {
	User      telegramWebAppUser
	ExpiresAt time.Time
}

type MiniAppSessionStore interface {
	CreateFromInitData(context.Context, telegramWebAppUser, string) (string, time.Time, error)
	Authenticate(context.Context, string) (MiniAppSessionIdentity, error)
	Revoke(context.Context, string) error
}

// MiniAppSessionBulkRevoker invalidates every active session for an account.
type MiniAppSessionBulkRevoker interface {
	RevokeAllForTelegramUser(context.Context, int64) error
}

type miniAppSessionContextKey struct{}

type miniAppSessionPayload struct {
	User      telegramWebAppUser `json:"user"`
	ExpiresAt time.Time          `json:"expires_at"`
}

var createMiniAppSessionScript = redis.NewScript(`
if redis.call('SET', KEYS[1], '1', 'PX', ARGV[1], 'NX') == false then
  return 0
end
redis.call('SET', KEYS[2], ARGV[2], 'PX', ARGV[3])
redis.call('SADD', KEYS[3], KEYS[2])
redis.call('PEXPIRE', KEYS[3], ARGV[3])
return 1
`)

var revokeAllMiniAppSessionsScript = redis.NewScript(`
local session_keys = redis.call('SMEMBERS', KEYS[1])
for _, session_key in ipairs(session_keys) do
  redis.call('DEL', session_key)
end
redis.call('DEL', KEYS[1])
return #session_keys
`)

type RedisMiniAppSessionStore struct {
	client redis.UniversalClient
	now    func() time.Time
}

func NewRedisMiniAppSessionStore(client redis.UniversalClient) *RedisMiniAppSessionStore {
	return &RedisMiniAppSessionStore{client: client, now: time.Now}
}

// CreateFromInitData consumes the signed Telegram payload once and issues a
// random opaque cookie token. Redis stores only its digest and verified identity.
func (s *RedisMiniAppSessionStore) CreateFromInitData(
	ctx context.Context,
	user telegramWebAppUser,
	initData string,
) (string, time.Time, error) {
	if s == nil || s.client == nil {
		return "", time.Time{}, errors.New("Mini App session store is not configured")
	}
	if user.ID <= 0 || strings.TrimSpace(initData) == "" || len(initData) > 8<<10 {
		return "", time.Time{}, ErrInvalidMiniAppSession
	}
	token, tokenDigest, err := auth.NewSessionToken()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("generate Mini App session token: %w", err)
	}
	// Key replay prevention by Telegram's signed hash, not the raw query string.
	// Parameter reordering or alternate URL encoding must not create a new session.
	replayDigest, err := miniAppInitDataReplayDigest(initData)
	if err != nil {
		return "", time.Time{}, ErrInvalidMiniAppSession
	}
	expiresAt := s.now().UTC().Add(miniAppSessionTTL)
	payload, err := json.Marshal(miniAppSessionPayload{User: user, ExpiresAt: expiresAt})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("encode Mini App session: %w", err)
	}
	// The shared hash tag keeps both keys in the same Redis Cluster slot.
	replayKey := miniAppInitDataReplayRedisKey(replayDigest)
	sessionKey := miniAppSessionRedisKey(tokenDigest)
	userSessionsKey := miniAppUserSessionsRedisKey(user.ID)
	requestCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := createMiniAppSessionScript.Run(requestCtx, s.client, []string{replayKey, sessionKey, userSessionsKey},
		miniAppInitDataReplayTTL.Milliseconds(), string(payload), miniAppSessionTTL.Milliseconds(),
	).Result()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("create Mini App session in Redis: %w", err)
	}
	created, ok := raw.(int64)
	if !ok || (created != 0 && created != 1) {
		return "", time.Time{}, errors.New("Redis Mini App session store returned malformed result")
	}
	if created == 0 {
		return "", time.Time{}, ErrMiniAppInitDataReplay
	}
	return token, expiresAt, nil
}

func (s *RedisMiniAppSessionStore) Authenticate(ctx context.Context, token string) (MiniAppSessionIdentity, error) {
	if s == nil || s.client == nil {
		return MiniAppSessionIdentity{}, errors.New("Mini App session store is not configured")
	}
	digest, ok := miniAppSessionTokenDigest(token)
	if !ok {
		return MiniAppSessionIdentity{}, ErrInvalidMiniAppSession
	}
	requestCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	key := miniAppSessionRedisKey(digest)
	raw, err := s.client.Get(requestCtx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return MiniAppSessionIdentity{}, ErrInvalidMiniAppSession
	}
	if err != nil {
		return MiniAppSessionIdentity{}, fmt.Errorf("read Mini App session from Redis: %w", err)
	}
	var payload miniAppSessionPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return MiniAppSessionIdentity{}, fmt.Errorf("decode Mini App session from Redis: %w", err)
	}
	if payload.User.ID <= 0 || payload.ExpiresAt.IsZero() || !payload.ExpiresAt.After(s.now()) {
		_ = s.client.Del(context.Background(), key).Err()
		return MiniAppSessionIdentity{}, ErrInvalidMiniAppSession
	}
	return MiniAppSessionIdentity{User: payload.User, ExpiresAt: payload.ExpiresAt}, nil
}

func (s *RedisMiniAppSessionStore) Revoke(ctx context.Context, token string) error {
	if s == nil || s.client == nil {
		return errors.New("Mini App session store is not configured")
	}
	digest, ok := miniAppSessionTokenDigest(token)
	if !ok {
		return nil
	}
	requestCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.client.Del(requestCtx, miniAppSessionRedisKey(digest)).Err(); err != nil {
		return fmt.Errorf("revoke Mini App session in Redis: %w", err)
	}
	return nil
}

func (s *RedisMiniAppSessionStore) RevokeAllForTelegramUser(ctx context.Context, telegramID int64) error {
	if s == nil || s.client == nil {
		return errors.New("Mini App session store is not configured")
	}
	if telegramID <= 0 {
		return ErrInvalidMiniAppSession
	}
	requestCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	key := miniAppUserSessionsRedisKey(telegramID)
	if err := revokeAllMiniAppSessionsScript.Run(requestCtx, s.client, []string{key}).Err(); err != nil {
		return fmt.Errorf("revoke all Mini App sessions for Telegram user: %w", err)
	}
	return nil
}

func miniAppInitDataReplayDigest(initData string) ([32]byte, error) {
	var zero [32]byte
	values, err := url.ParseQuery(initData)
	if err != nil {
		return zero, err
	}
	hashValues := values["hash"]
	if len(hashValues) != 1 || hashValues[0] == "" {
		return zero, errors.New("Telegram initData must contain exactly one hash")
	}
	signature, err := hex.DecodeString(hashValues[0])
	if err != nil || len(signature) != sha256.Size {
		return zero, errors.New("Telegram initData hash is malformed")
	}
	return sha256.Sum256(signature), nil
}

func miniAppInitDataReplayRedisKey(digest [32]byte) string {
	return "miniapp-initdata-used:{sessions}:" + hex.EncodeToString(digest[:])
}

func miniAppSessionTokenDigest(token string) ([32]byte, bool) {
	var zero [32]byte
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return zero, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return zero, false
	}
	return auth.HashToken(token), true
}

func miniAppSessionRedisKey(digest [32]byte) string {
	// Rotate the namespace so sessions issued before the account-session index
	// existed cannot remain valid but unindexed after a personal-data erasure.
	return "miniapp-session:v2:{sessions}:" + hex.EncodeToString(digest[:])
}

func miniAppSessionUserFromRequest(r *http.Request) (telegramWebAppUser, bool) {
	identity, ok := r.Context().Value(miniAppSessionContextKey{}).(MiniAppSessionIdentity)
	return identity.User, ok && identity.User.ID > 0
}

// miniAppRequestSecurityMiddleware validates browser-provided request metadata
// before any Mini App endpoint (including session exchange/status/logout) runs.
func miniAppRequestSecurityMiddleware(next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/miniapp/") {
			next.ServeHTTP(w, r)
			return
		}
		setNoStoreHeaders(w)
		if !miniAppRequestOriginAllowed(r) {
			writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// miniAppRequestOriginAllowed requires a same-origin Origin on state-changing
// methods. If Origin is supplied on a safe method, it must still match. When
// Fetch Metadata is available, only same-origin requests are accepted.
func miniAppRequestOriginAllowed(r *http.Request) bool {
	fetchSiteValues := r.Header.Values("Sec-Fetch-Site")
	if len(fetchSiteValues) > 1 {
		return false
	}
	if len(fetchSiteValues) == 1 &&
		strings.ToLower(strings.TrimSpace(fetchSiteValues[0])) != "same-origin" {
		return false
	}

	origins := r.Header.Values("Origin")
	if len(origins) > 0 {
		return sameOrigin(r)
	}
	return !isUnsafeMethod(r.Method)
}

// NewMiniAppSessionMiddleware authenticates private Mini App API routes with
// the server-side cookie. Session exchange/status/logout bypass this cookie layer.
func NewMiniAppSessionMiddleware(next http.Handler, sessions MiniAppSessionStore, botToken string, cookieSecure bool) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/miniapp/") {
			next.ServeHTTP(w, r)
			return
		}
		if (r.URL.Path == "/api/v1/miniapp/auth/session" &&
			(r.Method == http.MethodPost || r.Method == http.MethodGet)) ||
			(r.URL.Path == "/api/v1/miniapp/auth/logout" && r.Method == http.MethodPost) {
			next.ServeHTTP(w, r)
			return
		}
		setNoStoreHeaders(w)
		if sessions == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
			return
		}
		cookie, err := r.Cookie(miniAppSessionCookieName)
		if err != nil || cookie.Value == "" {
			clearMiniAppSessionCookie(w, cookieSecure)
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
			return
		}
		identity, err := sessions.Authenticate(r.Context(), cookie.Value)
		if errors.Is(err, ErrInvalidMiniAppSession) {
			clearMiniAppSessionCookie(w, cookieSecure)
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
			return
		}
		if identity.User.ID <= 0 || identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
			clearMiniAppSessionCookie(w, cookieSecure)
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
			return
		}
		// The opaque cookie authenticates the session; the signed Telegram payload
		// binds that cookie to the Telegram account active in this WebView.
		// This prevents a shared cookie jar or a second tab from silently switching users.
		signedUser, _, err := parseAndVerifyTelegramWebAppInitData(
			r.Header.Get(miniAppInitDataHeader), botToken,
		)
		if err != nil || signedUser.ID != identity.User.ID {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
			return
		}
		ctx := context.WithValue(r.Context(), miniAppSessionContextKey{}, identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *miniAppHandler) createSession(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if h.deps.Sessions == nil || h.deps.BotToken == "" {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	initData := r.Header.Get(miniAppInitDataHeader)
	if len(initData) == 0 || len(initData) > 8<<10 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	user, err := validateTelegramWebAppInitData(initData, h.deps.BotToken, time.Now())
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	token, expiresAt, err := h.deps.Sessions.CreateFromInitData(r.Context(), user, initData)
	if errors.Is(err, ErrMiniAppInitDataReplay) {
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "telegram_auth_replayed"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	setMiniAppSessionCookie(w, token, expiresAt, h.deps.CookieSecure)
	w.WriteHeader(http.StatusNoContent)
}

func (h *miniAppHandler) checkSession(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if h.deps.Sessions == nil || h.deps.BotToken == "" {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	// A live session may outlast the 10-minute exchange window, so this check
	// verifies the HMAC and account identity but does not refresh its expiry.
	currentUser, _, err := parseAndVerifyTelegramWebAppInitData(
		r.Header.Get(miniAppInitDataHeader), h.deps.BotToken,
	)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	cookie, err := r.Cookie(miniAppSessionCookieName)
	if err != nil || cookie.Value == "" {
		clearMiniAppSessionCookie(w, h.deps.CookieSecure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	identity, err := h.deps.Sessions.Authenticate(r.Context(), cookie.Value)
	if errors.Is(err, ErrInvalidMiniAppSession) {
		clearMiniAppSessionCookie(w, h.deps.CookieSecure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	if identity.User.ID <= 0 || identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
		clearMiniAppSessionCookie(w, h.deps.CookieSecure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	if identity.User.ID != currentUser.ID {
		// In-app browsers may share a cookie jar across Telegram account switches.
		// Revoke the stale identity before the frontend exchanges a new initData.
		if err := h.deps.Sessions.Revoke(r.Context(), cookie.Value); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
			return
		}
		clearMiniAppSessionCookie(w, h.deps.CookieSecure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *miniAppHandler) logoutSession(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if cookie, err := r.Cookie(miniAppSessionCookieName); err == nil && cookie.Value != "" {
		if h.deps.Sessions == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
			return
		}
		if err := h.deps.Sessions.Revoke(r.Context(), cookie.Value); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
			return
		}
	}
	clearMiniAppSessionCookie(w, h.deps.CookieSecure)
	w.WriteHeader(http.StatusNoContent)
}

func setMiniAppSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time, secure bool) {
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name: miniAppSessionCookieName, Value: token, Path: "/api/v1/miniapp/",
		Expires: expiresAt, MaxAge: maxAge, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	})
}

func clearMiniAppSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name: miniAppSessionCookieName, Value: "", Path: "/api/v1/miniapp/",
		Expires: time.Unix(1, 0).UTC(), MaxAge: -1, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	})
}

func miniAppUserSessionsRedisKey(telegramID int64) string {
	return fmt.Sprintf("miniapp-user-sessions:{sessions}:%d", telegramID)
}
