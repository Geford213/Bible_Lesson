package httpserver

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

func isStaffMFARecoveryCode(code string) bool {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(normalized) != 16 {
		return false
	}
	for _, r := range normalized {
		if !((r >= 'A' && r <= 'Z') || (r >= '2' && r <= '7')) {
			return false
		}
	}
	return true
}

func (h handlers) staffLogin(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}

	var input staffLoginRequest
	if err := decodeJSONBody(w, r, &input); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	if h.loginLimiter == nil {
		h.logger.Error("ограничитель попыток входа не настроен")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	finish, retryAfter, allowed, limitErr := beginStaffPasswordAuthenticationAttempt(
		r.Context(), h.loginLimiter, loginClientIP(r), input.Email,
	)
	if limitErr != nil {
		h.logger.Error("ограничитель попыток входа недоступен", "error", limitErr)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if !allowed {
		w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
		return
	}
	completed := false
	complete := func(outcome StaffLoginAttemptOutcome) bool {
		if completed {
			return true
		}
		completed = true
		if err := finish(outcome); err != nil {
			h.logger.Error("не удалось завершить учёт попытки входа", "error", err)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return false
		}
		return true
	}
	defer func() {
		if !completed {
			if err := finish(LoginOutcomeNeutral); err != nil {
				h.logger.Error("не удалось освободить резерв попытки входа", "error", err)
			}
		}
	}()

	if !waitForStaffAuthenticationDelay(r.Context(), retryAfter) {
		_ = complete(LoginOutcomeNeutral)
		return
	}

	trustedDeviceToken := ""
	if cookie, cookieErr := r.Cookie(staffTrustedDeviceCookieName); cookieErr == nil {
		trustedDeviceToken = cookie.Value
	}
	var result staffLoginResult
	deviceAPI, supportsTrustedDevice := h.staffAuth.(staffTrustedDeviceAuthAPI)
	if supportsTrustedDevice {
		result, err = deviceAPI.LoginWithTrustedDevice(
			r.Context(), input.Email, input.Password, trustedDeviceToken,
			normalizeStaffUserAgent(r.UserAgent()), loginClientIP(r),
		)
	} else {
		result, err = h.staffAuth.Login(r.Context(), input.Email, input.Password)
	}
	if errors.Is(err, errInvalidStaffCredentials) {
		if !complete(LoginOutcomeFailure) {
			return
		}
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_credentials"})
		return
	}
	if errors.Is(err, identityapi.ErrConflict) {
		if !complete(LoginOutcomeNeutral) {
			return
		}
		w.Header().Set("Retry-After", "10")
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
		return
	}
	if err != nil {
		if !complete(LoginOutcomeNeutral) {
			return
		}
		h.writeInternalError(w, err, "ошибка входа сотрудника")
		return
	}
	if _, supportsMFA := h.staffAuth.(StaffMFAAuthAPI); !supportsMFA {
		if result.SessionToken != "" {
			if revokeErr := h.staffAuth.Logout(r.Context(), result.SessionToken); revokeErr != nil {
				h.logger.Error("не удалось отозвать сессию без MFA-поддержки", "error", revokeErr)
			}
		}
		if !complete(LoginOutcomeNeutral) {
			return
		}
		h.logger.Error("MFA-совместимый сервис авторизации не настроен")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if result.MFARequired {
		if result.MFAChallengeToken == "" || result.SessionToken != "" || result.CSRFToken != "" ||
			(result.MFAEnrollment && (result.TOTPSecret == "" || !strings.HasPrefix(result.TOTPUri, "otpauth://totp/"))) {
			if !complete(LoginOutcomeNeutral) {
				return
			}
			h.logger.Error("сервис авторизации вернул неполный MFA challenge")
			writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
			return
		}
		// A password-authenticated challenge is not a failed login. Wrong
		// second-factor codes are counted by the shared limiter in staffMFAVerify.
		if trustedDeviceToken != "" {
			clearStaffTrustedDeviceCookie(w, h.cookieSecure)
		}
		if !complete(LoginOutcomeNeutral) {
			return
		}
		writeJSON(w, http.StatusOK, staffMFAChallengeResponse{
			MFARequired: true, MFAEnrollment: result.MFAEnrollment,
			ChallengeToken: result.MFAChallengeToken, TOTPSecret: result.TOTPSecret, TOTPUri: result.TOTPUri,
		})
		return
	}
	// A direct session is accepted only when the request actually carried a
	// device token. The production auth service validates it before returning.
	if !supportsTrustedDevice || trustedDeviceToken == "" || result.StaffID <= 0 || result.Email == "" ||
		result.SessionToken == "" || result.CSRFToken == "" || !result.ExpiresAt.After(time.Now()) {
		if !complete(LoginOutcomeNeutral) {
			return
		}
		h.logger.Error("сервис авторизации вернул неполные данные сессии")
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if !complete(LoginOutcomeSuccess) {
		return
	}
	if recorder, ok := h.loginLimiter.(staffLoginSuccessRecorder); ok {
		if err := recorder.RecordSuccessfulLogin(r.Context(), loginClientIP(r), result.Email); err != nil {
			h.logger.Error("не удалось сбросить лимиты после входа с доверенного устройства", "error", err)
			if revokeErr := h.staffAuth.Logout(r.Context(), result.SessionToken); revokeErr != nil {
				h.logger.Error("не удалось отозвать сессию после ошибки лимитера", "error", revokeErr)
			}
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
	}

	setStaffAuthCookies(w, result.SessionToken, result.CSRFToken, result.ExpiresAt, h.cookieSecure)
	writeJSON(w, http.StatusOK, staffLoginResponse{Staff: staffIdentityResponse{
		ID: result.StaffID, DisplayName: result.DisplayName, Email: result.Email,
		Roles: result.Roles, MustChangePassword: result.MustChangePassword,
	}})
}

func (h handlers) staffMFAVerify(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffMFAVerifyRequest
	if err := decodeJSONBody(w, r, &input); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}
	if len(input.ChallengeToken) != 43 || strings.TrimSpace(input.Code) == "" || len(input.Code) > 64 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	mfaAPI, ok := h.staffAuth.(StaffMFAAuthAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if h.loginLimiter == nil {
		h.logger.Error("ограничитель MFA не настроен")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}

	stagedLimiter, ok := h.loginLimiter.(staffMFAStagedRateLimiter)
	if !ok {
		h.logger.Error("двухэтапный MFA rate limiter не настроен")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	clientIP := loginClientIP(r)
	ipFinish, ipRetryAfter, ipAllowed, limitErr := stagedLimiter.BeginMFAIPOnly(r.Context(), clientIP)
	if limitErr != nil {
		h.logger.Error("предварительный IP-лимитер MFA недоступен", "error", limitErr)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if !ipAllowed {
		w.Header().Set("Retry-After", formatRetryAfter(ipRetryAfter))
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
		return
	}

	ipCompleted := false
	var accountFinish func(StaffLoginAttemptOutcome) error
	accountCompleted := false
	finishAttempt := func(outcome StaffLoginAttemptOutcome) error {
		var firstErr error
		if accountFinish != nil && !accountCompleted {
			accountCompleted = true
			if err := accountFinish(outcome); err != nil {
				firstErr = err
			}
		}
		if !ipCompleted {
			ipCompleted = true
			if err := ipFinish(outcome); firstErr == nil && err != nil {
				firstErr = err
			}
		}
		return firstErr
	}
	defer func() {
		if !ipCompleted || (accountFinish != nil && !accountCompleted) {
			if err := finishAttempt(LoginOutcomeNeutral); err != nil {
				h.logger.Error("не удалось освободить MFA rate-limit reservation", "error", err)
			}
		}
	}()

	// The IP reservation protects this lookup, including unknown/expired challenges.
	// A caller-controlled challenge token is never used as an account identity.
	limiterIdentity := ""
	email, identityErr := mfaAPI.MFAChallengeEmail(r.Context(), input.ChallengeToken)
	switch {
	case identityErr == nil && strings.TrimSpace(email) != "":
		limiterIdentity = strings.ToLower(strings.TrimSpace(email))
	case errors.Is(identityErr, errInvalidMFACode):
		// Unknown/expired challenge is constrained by the preliminary IP bucket.
	case identityErr != nil:
		_ = finishAttempt(LoginOutcomeNeutral)
		h.logger.Error("не удалось определить владельца MFA challenge", "error", identityErr)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	default:
		_ = finishAttempt(LoginOutcomeNeutral)
		h.logger.Error("сервис MFA вернул пустой идентификатор владельца challenge")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}

	recoveryCode := isStaffMFARecoveryCode(input.Code)
	var retryAfter time.Duration
	if limiterIdentity != "" {
		reservedFinish, accountRetryAfter, allowed, reserveErr := stagedLimiter.BeginMFAAccountAuthentication(
			r.Context(), clientIP, limiterIdentity, recoveryCode,
		)
		retryAfter = accountRetryAfter
		if reserveErr != nil {
			_ = finishAttempt(LoginOutcomeNeutral)
			h.logger.Error("account-level MFA rate limiter недоступен", "error", reserveErr)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		if !allowed {
			_ = finishAttempt(LoginOutcomeNeutral)
			w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
			return
		}
		accountFinish = reservedFinish
	}
	if !waitForStaffAuthenticationDelay(r.Context(), retryAfter) {
		_ = finishAttempt(LoginOutcomeNeutral)
		return
	}

	var result staffLoginResult
	if deviceAPI, ok := mfaAPI.(interface {
		VerifyMFAWithDevice(context.Context, string, string, string, string) (staffLoginResult, error)
	}); ok {
		result, err = deviceAPI.VerifyMFAWithDevice(
			r.Context(), input.ChallengeToken, input.Code,
			normalizeStaffUserAgent(r.UserAgent()), clientIP,
		)
	} else {
		result, err = mfaAPI.VerifyMFA(r.Context(), input.ChallengeToken, input.Code)
	}
	if errors.Is(err, errInvalidMFACode) {
		if finishErr := finishAttempt(LoginOutcomeFailure); finishErr != nil {
			h.logger.Error("не удалось учесть неудачную проверку MFA", "error", finishErr)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_code"})
		return
	}
	if err != nil {
		_ = finishAttempt(LoginOutcomeNeutral)
		h.writeInternalError(w, err, "ошибка подтверждения MFA сотрудника")
		return
	}
	if result.StaffID <= 0 || result.SessionToken == "" || result.CSRFToken == "" ||
		!result.ExpiresAt.After(time.Now()) {
		_ = finishAttempt(LoginOutcomeNeutral)
		h.logger.Error("сервис MFA вернул неполные данные сессии")
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if finishErr := finishAttempt(LoginOutcomeSuccess); finishErr != nil {
		h.logger.Error("не удалось завершить учёт успешной проверки MFA", "error", finishErr)
		if revokeErr := h.staffAuth.Logout(r.Context(), result.SessionToken); revokeErr != nil {
			h.logger.Error("не удалось отозвать сессию после ошибки лимитера MFA", "error", revokeErr)
		}
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if recorder, ok := h.loginLimiter.(staffLoginSuccessRecorder); ok {
		if err := recorder.RecordSuccessfulLogin(r.Context(), loginClientIP(r), result.Email); err != nil {
			h.logger.Error("не удалось сбросить лимиты после успешной MFA", "error", err)
			if revokeErr := h.staffAuth.Logout(r.Context(), result.SessionToken); revokeErr != nil {
				h.logger.Error("не удалось отозвать сессию после ошибки лимитера MFA", "error", revokeErr)
			}
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
	}
	setStaffAuthCookies(w, result.SessionToken, result.CSRFToken, result.ExpiresAt, h.cookieSecure)
	if result.TrustedDeviceToken != "" && result.TrustedDeviceExpiresAt.After(time.Now()) {
		setStaffTrustedDeviceCookie(w, result.TrustedDeviceToken, result.TrustedDeviceExpiresAt, h.cookieSecure)
	}
	writeJSON(w, http.StatusOK, staffMFAVerifyResponse{
		Staff: staffIdentityResponse{
			ID: result.StaffID, DisplayName: result.DisplayName, Email: result.Email,
			Roles: result.Roles, MustChangePassword: result.MustChangePassword,
		},
		RecoveryCodes: result.RecoveryCodes,
	})
}

func (h handlers) staffLogout(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}

	sessionCookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || sessionCookie.Value == "" {
		clearStaffAuthCookies(w, h.cookieSecure)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	identity, err := h.staffAuth.AuthenticateSession(r.Context(), sessionCookie.Value)
	if errors.Is(err, errInvalidStaffSession) {
		clearStaffAuthCookies(w, h.cookieSecure)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		h.writeInternalError(w, err, "ошибка проверки сессии при выходе сотрудника")
		return
	}
	if !h.csrfMatchesSession(r, identity, sessionCookie.Value) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "csrf_token_invalid"})
		return
	}

	if err := h.staffAuth.Logout(r.Context(), sessionCookie.Value); err != nil {
		h.writeInternalError(w, err, "ошибка выхода сотрудника")
		return
	}
	clearStaffAuthCookies(w, h.cookieSecure)
	w.WriteHeader(http.StatusNoContent)
}
