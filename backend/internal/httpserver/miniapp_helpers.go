package httpserver

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func miniAppPathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	value, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || value <= 0 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_id"})
		return 0, false
	}
	return value, true
}

func decodeMiniAppJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, miniAppMaxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return false
	}
	return true
}

func writeMiniAppDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, http.StatusNotFound, apiErrorResponse{Error: "not_found"})
	case errors.Is(err, domain.ErrInvalidInput):
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
	case errors.Is(err, domain.ErrNoCurator):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "no_curator_available"})
	case errors.Is(err, domain.ErrActiveCourse):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "active_course_exists"})
	case errors.Is(err, domain.ErrLegacyProgress):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "legacy_progress"})
	case errors.Is(err, domain.ErrInvalidState), errors.Is(err, domain.ErrConflict):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "invalid_state"})
	default:
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
	}
}

func validateTelegramWebAppInitData(raw, botToken string, now time.Time) (telegramWebAppUser, error) {
	user, issuedAt, err := parseAndVerifyTelegramWebAppInitData(raw, botToken)
	if err != nil {
		return telegramWebAppUser{}, err
	}
	age := now.Sub(issuedAt)
	if age > miniAppMaxInitDataAge || age < -miniAppFutureInitDataSkew {
		return telegramWebAppUser{}, errors.New("Telegram Web App data is expired or from the future")
	}
	return user, nil
}

func parseAndVerifyTelegramWebAppInitData(raw, botToken string) (telegramWebAppUser, time.Time, error) {
	if strings.TrimSpace(raw) == "" || len(raw) > 8<<10 || strings.TrimSpace(botToken) == "" {
		return telegramWebAppUser{}, time.Time{}, errors.New("missing Telegram Web App data")
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return telegramWebAppUser{}, time.Time{}, errors.New("invalid Telegram Web App data")
	}
	for _, items := range values {
		if len(items) != 1 {
			return telegramWebAppUser{}, time.Time{}, errors.New("duplicate Telegram Web App parameter")
		}
	}
	providedHash, err := hex.DecodeString(values.Get("hash"))
	if err != nil || len(providedHash) != sha256.Size {
		return telegramWebAppUser{}, time.Time{}, errors.New("invalid Telegram Web App hash")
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
	_, _ = secret.Write([]byte(botToken))
	check := hmac.New(sha256.New, secret.Sum(nil))
	_, _ = check.Write([]byte(dataCheckString))
	if subtle.ConstantTimeCompare(check.Sum(nil), providedHash) != 1 {
		return telegramWebAppUser{}, time.Time{}, errors.New("Telegram Web App hash mismatch")
	}

	authDate, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil || authDate <= 0 {
		return telegramWebAppUser{}, time.Time{}, errors.New("invalid Telegram Web App auth date")
	}
	var user telegramWebAppUser
	if err := json.Unmarshal([]byte(values.Get("user")), &user); err != nil || user.ID <= 0 {
		return telegramWebAppUser{}, time.Time{}, errors.New("invalid Telegram Web App user")
	}
	return user, time.Unix(authDate, 0), nil
}

