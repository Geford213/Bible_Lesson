package httpserver

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type staffMFASecurityStatusResponse struct {
	Enabled                    bool       `json:"mfa_enabled"`
	DeviceConnected            bool       `json:"totp_device_connected"`
	ConfiguredAt               *time.Time `json:"configured_at,omitempty"`
	RecoveryCodesRemaining     int        `json:"recovery_codes_remaining"`
	RecoveryCodesLastRotatedAt *time.Time `json:"recovery_codes_last_rotated_at,omitempty"`
	DeviceRotationPending      bool       `json:"device_rotation_pending"`
	DeviceRotationID           *int64     `json:"device_rotation_id,omitempty"`
	DeviceRotationExpiresAt    *time.Time `json:"device_rotation_expires_at,omitempty"`
}

type staffMFADeviceRotationStartRequest struct {
	CurrentPassword string `json:"current_password"`
	CurrentTOTP     string `json:"current_totp"`
}

type staffMFADeviceRotationStartResponse struct {
	RotationID int64     `json:"rotation_id"`
	TOTPSecret string    `json:"totp_secret"`
	TOTPUri    string    `json:"totp_uri"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type staffMFADeviceRotationCompleteRequest struct {
	RotationID int64  `json:"rotation_id"`
	NewTOTP    string `json:"new_totp"`
}

type staffMFADeviceRotationCancelRequest struct {
	RotationID int64 `json:"rotation_id"`
}

type staffMFARecoveryCodesRotateRequest struct {
	CurrentPassword string `json:"current_password"`
	CurrentTOTP     string `json:"current_totp"`
}

type staffMFARecoveryCodesResponse struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

func staffMFAIdentityFromRequest(r *http.Request) (domain.StaffSessionIdentity, bool) {
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	return identity, ok && identity.StaffID > 0
}

func staffMFASessionHash(r *http.Request) ([32]byte, bool) {
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || len(cookie.Value) != 43 {
		return [32]byte{}, false
	}
	return auth.HashToken(cookie.Value), true
}

func staffMFASessionToken(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || len(cookie.Value) != 43 {
		return "", false
	}
	return cookie.Value, true
}

type legacyStaffMFATokenAdapter struct {
	legacy StaffMFASelfManagementAPI
}

func (a legacyStaffMFATokenAdapter) GetStaffMFAStatus(
	ctx context.Context,
	staffID int64,
) (domain.StaffMFAStatus, error) {
	return a.legacy.GetStaffMFAStatus(ctx, staffID)
}

func (a legacyStaffMFATokenAdapter) StartStaffMFADeviceRotation(
	ctx context.Context,
	staffID int64,
	token, password, totp string,
) (service.StaffMFADeviceRotationStart, error) {
	if token == "" {
		return service.StaffMFADeviceRotationStart{}, domain.ErrInvalidInput
	}
	return a.legacy.StartStaffMFADeviceRotation(ctx, staffID, auth.HashToken(token), password, totp)
}

func (a legacyStaffMFATokenAdapter) CompleteStaffMFADeviceRotation(
	ctx context.Context,
	staffID, rotationID int64,
	token, totp string,
) ([]string, error) {
	if token == "" {
		return nil, domain.ErrInvalidInput
	}
	return a.legacy.CompleteStaffMFADeviceRotation(ctx, staffID, rotationID, auth.HashToken(token), totp)
}

func (a legacyStaffMFATokenAdapter) CancelStaffMFADeviceRotation(
	ctx context.Context,
	staffID, rotationID int64,
	token string,
) error {
	if token == "" {
		return domain.ErrInvalidInput
	}
	return a.legacy.CancelStaffMFADeviceRotation(ctx, staffID, rotationID, auth.HashToken(token))
}

func (a legacyStaffMFATokenAdapter) RotateStaffMFARecoveryCodes(
	ctx context.Context,
	staffID int64,
	token, password, totp string,
) ([]string, error) {
	if token == "" {
		return nil, domain.ErrInvalidInput
	}
	return a.legacy.RotateStaffMFARecoveryCodes(ctx, staffID, auth.HashToken(token), password, totp)
}

func (h handlers) beginStaffMFASecurityAttempt(
	w http.ResponseWriter,
	r *http.Request,
	identity domain.StaffSessionIdentity,
) (func(StaffLoginAttemptOutcome), bool) {
	if h.loginLimiter == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return nil, false
	}
	// A namespaced IP key isolates self-service MFA operations from password
	// login reservations while retaining the shared Redis-backed account limits.
	finish, retryAfter, allowed, err := h.loginLimiter.Begin(
		r.Context(), "mfa-security:"+loginClientIP(r), identity.Email,
	)
	if err != nil {
		h.logger.Error("ограничитель операций MFA недоступен", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return nil, false
	}
	if !allowed {
		w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
		return nil, false
	}
	return func(outcome StaffLoginAttemptOutcome) {
		if err := finish(outcome); err != nil {
			// A successful DB transaction must still return its one-time recovery
			// codes. The reservation has a bounded Redis TTL and will self-expire.
			h.logger.Error("не удалось завершить учёт операции MFA", "error", err)
		}
	}, true
}

func (h handlers) staffMFASecurityStatus(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, identity, ok := h.staffMFASecurityAPIForRequest(w, r)
	if !ok {
		return
	}
	status, err := api.GetStaffMFAStatus(r.Context(), identity.StaffID)
	if err != nil {
		h.writeAPIError(w, err, "получить состояние MFA сотрудника")
		return
	}
	writeJSON(w, http.StatusOK, staffMFASecurityStatusResponse{
		Enabled: status.Enabled, DeviceConnected: status.DeviceConnected,
		ConfiguredAt: status.ConfiguredAt, RecoveryCodesRemaining: status.RecoveryCodesRemaining,
		RecoveryCodesLastRotatedAt: status.RecoveryCodesLastRotatedAt,
		DeviceRotationPending:      status.DeviceRotationPending,
		DeviceRotationID:           status.DeviceRotationID,
		DeviceRotationExpiresAt:    status.DeviceRotationExpiresAt,
	})
}

func (h handlers) staffMFASecurityAPIForRequest(
	w http.ResponseWriter,
	r *http.Request,
) (staffMFATokenSelfManagementAPI, domain.StaffSessionIdentity, bool) {
	identity, ok := staffMFAIdentityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return nil, domain.StaffSessionIdentity{}, false
	}
	if !identity.MFAAuthenticated {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "mfa_session_required"})
		return nil, domain.StaffSessionIdentity{}, false
	}
	if api, ok := h.staffAuth.(staffMFATokenSelfManagementAPI); ok {
		return api, identity, true
	}
	if legacy, ok := h.staffAuth.(StaffMFASelfManagementAPI); ok {
		return legacyStaffMFATokenAdapter{legacy: legacy}, identity, true
	}
	writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
	return nil, domain.StaffSessionIdentity{}, false
}

func decodeStaffMFASecurityJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return false
	}
	if err := decodeJSONBodyWithLimit(w, r, destination, maxStaffAdminBodyBytes); err != nil {
		writeInvalidAdminRequest(w, err)
		return false
	}
	return true
}

func (h handlers) staffMFADeviceRotationStart(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, identity, ok := h.staffMFASecurityAPIForRequest(w, r)
	if !ok {
		return
	}
	var input staffMFADeviceRotationStartRequest
	if !decodeStaffMFASecurityJSON(w, r, &input) {
		return
	}
	input.CurrentTOTP = strings.TrimSpace(input.CurrentTOTP)
	if input.CurrentPassword == "" || len(input.CurrentPassword) > 1024 || len(input.CurrentTOTP) != 6 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	sessionToken, ok := staffMFASessionToken(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	finish, allowed := h.beginStaffMFASecurityAttempt(w, r, identity)
	if !allowed {
		return
	}
	result, err := api.StartStaffMFADeviceRotation(
		r.Context(), identity.StaffID, sessionToken, input.CurrentPassword, input.CurrentTOTP,
	)
	if errors.Is(err, service.ErrInvalidMFAReauthentication) {
		finish(LoginOutcomeFailure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_reauthentication"})
		return
	}
	if err != nil {
		finish(LoginOutcomeNeutral)
		h.writeAPIError(w, err, "начать замену MFA-устройства")
		return
	}
	finish(LoginOutcomeNeutral)
	// The pending seed is returned exactly once. It is encrypted at rest and
	// never included in status responses, audit details or application logs.
	writeJSON(w, http.StatusCreated, staffMFADeviceRotationStartResponse{
		RotationID: result.RotationID, TOTPSecret: result.TOTPSecret,
		TOTPUri: result.TOTPUri, ExpiresAt: result.ExpiresAt,
	})
}

func (h handlers) staffMFADeviceRotationComplete(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, identity, ok := h.staffMFASecurityAPIForRequest(w, r)
	if !ok {
		return
	}
	var input staffMFADeviceRotationCompleteRequest
	if !decodeStaffMFASecurityJSON(w, r, &input) {
		return
	}
	input.NewTOTP = strings.TrimSpace(input.NewTOTP)
	if input.RotationID <= 0 || len(input.NewTOTP) != 6 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	sessionToken, ok := staffMFASessionToken(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	finish, allowed := h.beginStaffMFASecurityAttempt(w, r, identity)
	if !allowed {
		return
	}
	codes, err := api.CompleteStaffMFADeviceRotation(
		r.Context(), identity.StaffID, input.RotationID, sessionToken, input.NewTOTP,
	)
	if errors.Is(err, service.ErrInvalidMFACode) {
		finish(LoginOutcomeFailure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_new_totp"})
		return
	}
	if err != nil {
		finish(LoginOutcomeNeutral)
		h.writeAPIError(w, err, "подтвердить новое MFA-устройство")
		return
	}
	finish(LoginOutcomeNeutral)
	writeJSON(w, http.StatusOK, staffMFARecoveryCodesResponse{RecoveryCodes: codes})
}

func (h handlers) staffMFADeviceRotationCancel(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, identity, ok := h.staffMFASecurityAPIForRequest(w, r)
	if !ok {
		return
	}
	var input staffMFADeviceRotationCancelRequest
	if !decodeStaffMFASecurityJSON(w, r, &input) {
		return
	}
	sessionToken, ok := staffMFASessionToken(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	finish, allowed := h.beginStaffMFASecurityAttempt(w, r, identity)
	if !allowed {
		return
	}
	if err := api.CancelStaffMFADeviceRotation(r.Context(), identity.StaffID, input.RotationID, sessionToken); err != nil {
		finish(LoginOutcomeNeutral)
		h.writeAPIError(w, err, "отменить замену MFA-устройства")
		return
	}
	finish(LoginOutcomeNeutral)
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffMFARecoveryCodesRotate(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, identity, ok := h.staffMFASecurityAPIForRequest(w, r)
	if !ok {
		return
	}
	var input staffMFARecoveryCodesRotateRequest
	if !decodeStaffMFASecurityJSON(w, r, &input) {
		return
	}
	input.CurrentTOTP = strings.TrimSpace(input.CurrentTOTP)
	if input.CurrentPassword == "" || len(input.CurrentPassword) > 1024 || len(input.CurrentTOTP) != 6 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	sessionToken, ok := staffMFASessionToken(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	finish, allowed := h.beginStaffMFASecurityAttempt(w, r, identity)
	if !allowed {
		return
	}
	codes, err := api.RotateStaffMFARecoveryCodes(
		r.Context(), identity.StaffID, sessionToken, input.CurrentPassword, input.CurrentTOTP,
	)
	if errors.Is(err, service.ErrInvalidMFAReauthentication) {
		finish(LoginOutcomeFailure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_reauthentication"})
		return
	}
	if err != nil {
		finish(LoginOutcomeNeutral)
		h.writeAPIError(w, err, "перевыпустить резервные коды MFA")
		return
	}
	finish(LoginOutcomeNeutral)
	writeJSON(w, http.StatusOK, staffMFARecoveryCodesResponse{RecoveryCodes: codes})
}
