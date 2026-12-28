package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/Quantum103/Tele_arch/auth-service/internal/service"
)

type apiErrorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func requireJSON(w http.ResponseWriter, r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return false
	}
	return true
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request body contains multiple JSON values")
		}
		return err
	}
	return nil
}

func writeDecodeError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		return
	}
	writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
}

func writeServiceError(w http.ResponseWriter, err error, logger interface{ Error(string, ...any) }) {
	switch {
	case errors.Is(err, service.ErrInvalidStaffCredentials):
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_credentials"})
	case errors.Is(err, service.ErrInvalidStaffSession):
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
	case errors.Is(err, service.ErrInvalidMFACode):
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_code"})
	case errors.Is(err, service.ErrInvalidMFAReauthentication):
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_reauthentication"})
	case errors.Is(err, domain.ErrForbidden):
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "forbidden"})
	case errors.Is(err, domain.ErrInvalidInput):
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, http.StatusNotFound, apiErrorResponse{Error: "not_found"})
	case errors.Is(err, domain.ErrConflict):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "conflict"})
	case errors.Is(err, domain.ErrInvalidState):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "invalid_state"})
	case errors.Is(err, domain.ErrRateLimited):
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
	default:
		if logger != nil {
			logger.Error("auth service request failed", "error", err)
		}
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
	}
}

func parsePositiveID(value string) (int64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(value, 10, 64)
	return id, err == nil && id > 0
}

func decodeAdminJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	if !requireJSON(w, r) {
		return false
	}
	if err := decodeJSONBody(w, r, destination, maxStaffAdminBodyBytes); err != nil {
		writeDecodeError(w, err)
		return false
	}
	return true
}
