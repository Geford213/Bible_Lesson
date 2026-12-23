package telegram

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

const maxInitDataSize = 8 << 10

// WebAppVerifier validates Telegram Web App initData using the bot token.
// Freshness is enforced by the application use case after cryptographic validation.
type WebAppVerifier struct {
	botToken string
}

func NewWebAppVerifier(botToken string) *WebAppVerifier {
	return &WebAppVerifier{botToken: strings.TrimSpace(botToken)}
}

var _ ports.TelegramWebAppVerifier = (*WebAppVerifier)(nil)

func (v *WebAppVerifier) Verify(
	ctx context.Context,
	raw string,
) (domain.VerifiedTelegramInitData, error) {
	if err := ctx.Err(); err != nil {
		return domain.VerifiedTelegramInitData{}, err
	}
	if v == nil || v.botToken == "" || strings.TrimSpace(raw) == "" || len(raw) > maxInitDataSize {
		return domain.VerifiedTelegramInitData{}, domain.ErrUnauthenticated
	}

	values, err := url.ParseQuery(raw)
	if err != nil {
		return domain.VerifiedTelegramInitData{}, domain.ErrUnauthenticated
	}
	for _, items := range values {
		if len(items) != 1 {
			return domain.VerifiedTelegramInitData{}, domain.ErrUnauthenticated
		}
	}

	hashValues := values["hash"]
	if len(hashValues) != 1 {
		return domain.VerifiedTelegramInitData{}, domain.ErrUnauthenticated
	}
	providedHash, err := hex.DecodeString(hashValues[0])
	if err != nil || len(providedHash) != sha256.Size {
		return domain.VerifiedTelegramInitData{}, domain.ErrUnauthenticated
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		if key != "hash" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		items := values[key]
		if len(items) == 0 {
			pairs = append(pairs, key+"=")
			continue
		}
		pairs = append(pairs, key+"="+items[0])
	}
	dataCheckString := strings.Join(pairs, "\n")

	secret := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = secret.Write([]byte(v.botToken))
	check := hmac.New(sha256.New, secret.Sum(nil))
	_, _ = check.Write([]byte(dataCheckString))
	if subtle.ConstantTimeCompare(check.Sum(nil), providedHash) != 1 {
		return domain.VerifiedTelegramInitData{}, domain.ErrUnauthenticated
	}

	authDate, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil || authDate <= 0 {
		return domain.VerifiedTelegramInitData{}, domain.ErrUnauthenticated
	}

	var user domain.TelegramUser
	if err := json.Unmarshal([]byte(values.Get("user")), &user); err != nil || !user.ID.Valid() {
		return domain.VerifiedTelegramInitData{}, domain.ErrUnauthenticated
	}

	return domain.VerifiedTelegramInitData{
		User:         user,
		AuthDate:     time.Unix(authDate, 0),
		ReplayDigest: sha256.Sum256(providedHash),
	}, nil
}
