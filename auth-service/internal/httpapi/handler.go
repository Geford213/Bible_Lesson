package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/Quantum103/Tele_arch/auth-service/internal/service"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Handler struct {
	api             AuthAPI
	logger          *slog.Logger
	cookieSecure    bool
	internalTokens  map[string]string
	internalToken   string // deprecated; retained for source compatibility only
	loginLimiter    StaffLoginRateLimiter
	actionLimiter   StaffSensitiveActionRateLimiter
	trustedProxies    []*net.IPNet
	telegramBotToken  string
	miniAppSessions   MiniAppSessionStore
	miniAppRateLimiter MiniAppRequestRateLimiter
}

func NewHandler(api AuthAPI, cfg Config) http.Handler {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	loginLimiter := cfg.LoginLimiter
	if loginLimiter == nil {
		loginLimiter = newStaffLoginLimiter()
	}
	actionLimiter := cfg.SensitiveActionLimiter
	if actionLimiter == nil {
		actionLimiter = newStaffSensitiveActionLimiter()
	}
	h := &Handler{
		api: api, logger: logger, cookieSecure: cfg.CookieSecure,
		internalTokens: cfg.InternalServiceTokens,
		loginLimiter: loginLimiter, actionLimiter: actionLimiter,
		trustedProxies: cfg.TrustedProxyCIDRs,
		telegramBotToken: strings.TrimSpace(cfg.TelegramBotToken),
		miniAppSessions: cfg.MiniAppSessions,
		miniAppRateLimiter: cfg.MiniAppRateLimiter,
	}

	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/staff/auth/login", h.audit("staff.auth.login", http.HandlerFunc(h.login)))
	mux.Handle("POST /api/v1/staff/auth/mfa/verify", h.audit("staff.auth.mfa.verify", http.HandlerFunc(h.verifyMFA)))
	mux.Handle("GET /api/v1/staff/auth/me", h.withSession(h.audit("staff.auth.me", http.HandlerFunc(h.me))))
	mux.Handle("POST /api/v1/staff/auth/logout", h.audit("staff.auth.logout", http.HandlerFunc(h.logout)))
	mux.Handle("POST /api/v1/staff/auth/password", h.withSession(h.withAction(staffActionCredentialReset, http.HandlerFunc(h.changePassword))))
	mux.Handle("GET /api/v1/staff/auth/mfa/status", h.withSession(h.audit("staff.auth.mfa.status", http.HandlerFunc(h.mfaStatus))))
	mux.Handle("POST /api/v1/staff/auth/mfa/device/rotation/start", h.withSession(h.withAction(staffActionMFASecurity, http.HandlerFunc(h.mfaDeviceRotationStart))))
	mux.Handle("POST /api/v1/staff/auth/mfa/device/rotation/complete", h.withSession(h.withAction(staffActionMFASecurity, http.HandlerFunc(h.mfaDeviceRotationComplete))))
	mux.Handle("POST /api/v1/staff/auth/mfa/device/rotation/cancel", h.withSession(h.withAction(staffActionMFASecurity, http.HandlerFunc(h.mfaDeviceRotationCancel))))
	mux.Handle("POST /api/v1/staff/auth/mfa/recovery-codes/rotate", h.withSession(h.withAction(staffActionMFASecurity, http.HandlerFunc(h.mfaRecoveryCodesRotate))))
	mux.Handle("GET /api/v1/staff/auth/sessions", h.withSession(h.audit("staff.auth.sessions.list", http.HandlerFunc(h.listSessions))))
	mux.Handle("DELETE /api/v1/staff/auth/sessions/{sessionID}", h.withSession(h.withAction(staffActionSessionControl, http.HandlerFunc(h.revokeSession))))
	mux.Handle("POST /api/v1/staff/auth/sessions/revoke-others", h.withSession(h.withAction(staffActionSessionControl, http.HandlerFunc(h.revokeOtherSessions))))

	internal := http.HandlerFunc(h.validateInternalSession)
	mux.Handle("POST /internal/v1/auth/session/validate", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service", "lessons", "importdocx"}, internal))
	registerMiniAppAuth(mux, h)
	registerStaffLifecycleInternal(mux, h)
	registerStaffAuthorizationInternal(mux, h)
	registerStaffActorRLSContextInternal(mux, h)

	var handler http.Handler = securityHeaders(mux)
	handler = NewMiniAppRequestRateLimitMiddleware(handler, h.telegramBotToken, h.miniAppRateLimiter)
	handler = NewMiniAppSessionMiddleware(handler, h.miniAppSessions, h.telegramBotToken, h.cookieSecure)
	handler = miniAppRequestSecurityMiddleware(handler)
	if len(h.trustedProxies) > 0 {
		handler = WithTrustedProxyCIDRs(handler, h.trustedProxies)
	}
	return handler
}

func (h *Handler) ready(w http.ResponseWriter) bool {
	if h.api == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return false
	}
	return true
}

type auditResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *auditResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (w *auditResponseWriter) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (h *Handler) audit(action string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := &auditResponseWriter{ResponseWriter: w}
		defer func() {
			h.logger.Info("staff authentication audit",
				"action", action,
				"method", r.Method,
				"path", r.URL.EscapedPath(),
				"status_code", recorder.statusCode(),
			)
		}()
		next.ServeHTTP(recorder, r)
	})
}

func (h *Handler) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoStoreHeaders(w)
		if !h.ready(w) {
			return
		}
		cookie, err := r.Cookie(staffSessionCookieName)
		if err != nil || cookie.Value == "" {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		identity, err := h.api.AuthenticateSession(r.Context(), cookie.Value)
		if errors.Is(err, service.ErrInvalidStaffSession) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		if err != nil {
			writeServiceError(w, err, h.logger)
			return
		}
		if identity.StaffID <= 0 || identity.Email == "" || !identity.MFAAuthenticated ||
			identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		if isUnsafeMethod(r.Method) {
			if !sameOrigin(r) {
				writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
				return
			}
			if !csrfMatches(r, identity) {
				writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "csrf_token_invalid"})
				return
			}
		}
		if identity.MustChangePassword &&
			r.URL.Path != "/api/v1/staff/auth/me" &&
			r.URL.Path != "/api/v1/staff/auth/password" {
			writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "password_change_required"})
			return
		}
		if err := h.api.TouchSession(r.Context(), cookie.Value, identity); err != nil {
			if errors.Is(err, service.ErrInvalidStaffSession) {
				writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			} else {
				writeServiceError(w, err, h.logger)
			}
			return
		}
		ctx := context.WithValue(r.Context(), staffSessionContextKey{}, identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *Handler) withAction(action string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
		if !ok || identity.StaffID <= 0 {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		retryAfter, allowed, err := h.actionLimiter.Allow(r.Context(), identity.StaffID, action)
		if err != nil {
			h.logger.Error("staff action limiter unavailable", "action", action, "error", err)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		if !allowed {
			w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func staffIdentity(result service.StaffLoginResult) staffIdentityResponse {
	return staffIdentityResponse{
		ID: result.StaffID, DisplayName: result.DisplayName, Email: result.Email,
		Roles: result.Roles, Permissions: result.Permissions, AuthorizationRevision: result.AuthorizationRevision,
		MustChangePassword: result.MustChangePassword,
	}
}

func identityResponse(identity domain.StaffSessionIdentity) staffIdentityResponse {
	return staffIdentityResponse{
		ID: identity.StaffID, DisplayName: identity.DisplayName, Email: identity.Email,
		Roles: identity.Roles, Permissions: identity.Permissions, AuthorizationRevision: identity.AuthorizationRevision,
		MustChangePassword: identity.MustChangePassword,
	}
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}
	if !h.ready(w) || !requireJSON(w, r) {
		return
	}
	var input staffLoginRequest
	if err := decodeJSONBody(w, r, &input, maxStaffLoginBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if h.loginLimiter == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	finish, retryAfter, allowed, err := beginStaffPasswordAuthenticationAttempt(
		r.Context(), h.loginLimiter, loginClientIP(r), input.Email,
	)
	if err != nil {
		h.logger.Error("staff login limiter unavailable", "error", err)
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
			h.logger.Error("failed to complete staff login rate limit", "error", err)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return false
		}
		return true
	}
	defer func() {
		if !completed {
			if err := finish(LoginOutcomeNeutral); err != nil {
				h.logger.Error("failed to release staff login rate limit", "error", err)
			}
		}
	}()
	if !waitForStaffAuthenticationDelay(r.Context(), retryAfter) {
		_ = complete(LoginOutcomeNeutral)
		return
	}

	result, err := h.api.Login(r.Context(), input.Email, input.Password)
	if errors.Is(err, service.ErrInvalidStaffCredentials) {
		if complete(LoginOutcomeFailure) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_credentials"})
		}
		return
	}
	if errors.Is(err, domain.ErrConflict) {
		if complete(LoginOutcomeNeutral) {
			w.Header().Set("Retry-After", "10")
			writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
		}
		return
	}
	if err != nil {
		_ = complete(LoginOutcomeNeutral)
		writeServiceError(w, err, h.logger)
		return
	}
	if !result.MFARequired || result.MFAChallengeToken == "" ||
		result.SessionToken != "" || result.CSRFToken != "" ||
		(result.MFAEnrollment && (result.TOTPSecret == "" || !strings.HasPrefix(result.TOTPUri, "otpauth://totp/"))) {
		_ = complete(LoginOutcomeNeutral)
		h.logger.Error("auth application returned an invalid MFA challenge")
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if !complete(LoginOutcomeNeutral) {
		return
	}
	writeJSON(w, http.StatusOK, staffMFAChallengeResponse{
		MFARequired: true, MFAEnrollment: result.MFAEnrollment,
		ChallengeToken: result.MFAChallengeToken,
		TOTPSecret: result.TOTPSecret, TOTPUri: result.TOTPUri,
	})
}

func (h *Handler) verifyMFA(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}
	if !h.ready(w) || !requireJSON(w, r) {
		return
	}
	var input staffMFAVerifyRequest
	if err := decodeJSONBody(w, r, &input, maxStaffLoginBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if len(input.ChallengeToken) != 43 || strings.TrimSpace(input.Code) == "" || len(input.Code) > 64 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	stagedLimiter, ok := h.loginLimiter.(staffMFAStagedRateLimiter)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	clientIP := loginClientIP(r)
	ipFinish, ipRetryAfter, ipAllowed, err := stagedLimiter.BeginMFAIPOnly(r.Context(), clientIP)
	if err != nil {
		h.logger.Error("MFA IP limiter unavailable", "error", err)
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
				h.logger.Error("failed to release MFA rate-limit reservation", "error", err)
			}
		}
	}()

	accountEmail, identityErr := h.api.MFAChallengeEmail(r.Context(), input.ChallengeToken)
	limiterIdentity := ""
	switch {
	case identityErr == nil && strings.TrimSpace(accountEmail) != "":
		limiterIdentity = strings.ToLower(strings.TrimSpace(accountEmail))
	case errors.Is(identityErr, service.ErrInvalidMFACode):
		// Expired or unknown challenges remain constrained by the IP bucket.
	case identityErr != nil:
		_ = finishAttempt(LoginOutcomeNeutral)
		writeServiceError(w, identityErr, h.logger)
		return
	default:
		_ = finishAttempt(LoginOutcomeNeutral)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	recoveryCode := service.IsStaffMFARecoveryCode(input.Code)
	var retryAfter time.Duration
	if limiterIdentity != "" {
		accountDone, wait, allowed, reserveErr := stagedLimiter.BeginMFAAccountAuthentication(
			r.Context(), clientIP, limiterIdentity, recoveryCode,
		)
		retryAfter = wait
		if reserveErr != nil {
			_ = finishAttempt(LoginOutcomeNeutral)
			h.logger.Error("MFA account limiter unavailable", "error", reserveErr)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		if !allowed {
			_ = finishAttempt(LoginOutcomeNeutral)
			w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
			return
		}
		accountFinish = accountDone
	}
	if !waitForStaffAuthenticationDelay(r.Context(), retryAfter) {
		_ = finishAttempt(LoginOutcomeNeutral)
		return
	}
	result, err := h.api.VerifyMFAWithDevice(
		r.Context(), input.ChallengeToken, input.Code,
		normalizeStaffUserAgent(r.UserAgent()), clientIP,
	)
	if errors.Is(err, service.ErrInvalidMFACode) {
		if finishErr := finishAttempt(LoginOutcomeFailure); finishErr != nil {
			h.logger.Error("failed to record unsuccessful MFA attempt", "error", finishErr)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_code"})
		return
	}
	if err != nil {
		_ = finishAttempt(LoginOutcomeNeutral)
		writeServiceError(w, err, h.logger)
		return
	}
	if result.StaffID <= 0 || result.SessionToken == "" || result.CSRFToken == "" ||
		!result.ExpiresAt.After(time.Now()) {
		_ = finishAttempt(LoginOutcomeNeutral)
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if err := finishAttempt(LoginOutcomeSuccess); err != nil {
		h.logger.Error("failed to complete successful MFA rate limit", "error", err)
		_ = h.api.Logout(r.Context(), result.SessionToken)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if recorder, ok := h.loginLimiter.(staffLoginSuccessRecorder); ok {
		if err := recorder.RecordSuccessfulLogin(r.Context(), clientIP, result.Email); err != nil {
			h.logger.Error("failed to reset rate limits after MFA", "error", err)
			_ = h.api.Logout(r.Context(), result.SessionToken)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
	}
	h.setStaffAuthCookies(w, result.SessionToken, result.CSRFToken, result.ExpiresAt)
	writeJSON(w, http.StatusOK, staffMFAVerifyResponse{
		Staff: staffIdentity(result), RecoveryCodes: result.RecoveryCodes,
	})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !h.ready(w) {
		return
	}
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		h.clearStaffAuthCookies(w)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	identity, err := h.api.AuthenticateSession(r.Context(), cookie.Value)
	if errors.Is(err, service.ErrInvalidStaffSession) {
		h.clearStaffAuthCookies(w)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	if !csrfMatches(r, identity) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "csrf_token_invalid"})
		return
	}
	if err := h.api.Logout(r.Context(), cookie.Value); err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	h.clearStaffAuthCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

func identityFromRequest(r *http.Request) (domain.StaffSessionIdentity, bool) {
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	return identity, ok && identity.StaffID > 0
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	h.refreshStaffCSRFCookieForSPA(w, r, identity)
	writeJSON(w, http.StatusOK, staffMeResponse{Staff: identityResponse(identity), ExpiresAt: identity.ExpiresAt})
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	var input changeStaffPasswordRequest
	if !decodeAdminJSON(w, r, &input) {
		return
	}
	if err := h.api.ChangePassword(r.Context(), identity.StaffID, input.CurrentPassword, input.NewPassword); err != nil {
		if errors.Is(err, service.ErrInvalidStaffCredentials) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_current_password"})
			return
		}
		writeServiceError(w, err, h.logger)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listSessions(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	sessions, err := h.api.ListSessions(r.Context(), identity, cookie.Value)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	if sessions == nil {
		sessions = []domain.StaffSessionInfo{}
	}
	for i := range sessions {
		if strings.TrimSpace(sessions[i].UserAgent) == "" {
			sessions[i].UserAgent = "Неизвестное устройство"
		}
	}
	writeJSON(w, http.StatusOK, staffSessionsResponse{Sessions: sessions})
}

func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	sessionID, ok := parsePositiveID(r.PathValue("sessionID"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	wasCurrent, err := h.api.RevokeSession(r.Context(), identity.StaffID, sessionID, cookie.Value)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	if wasCurrent {
		h.clearStaffAuthCookies(w)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) revokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	count, err := h.api.RevokeOtherSessions(r.Context(), identity.StaffID, cookie.Value)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeJSON(w, http.StatusOK, staffRevokeOthersResponse{RevokedCount: count})
}

func staffMFASessionHash(r *http.Request) ([32]byte, bool) {
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || len(cookie.Value) != 43 {
		return [32]byte{}, false
	}
	return auth.HashToken(cookie.Value), true
}

func (h *Handler) beginMFASecurityAttempt(w http.ResponseWriter, r *http.Request, identity domain.StaffSessionIdentity) (func(StaffLoginAttemptOutcome), bool) {
	finish, retryAfter, allowed, err := h.loginLimiter.Begin(r.Context(), "mfa-security:"+loginClientIP(r), identity.Email)
	if err != nil {
		h.logger.Error("MFA security limiter unavailable", "error", err)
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
			h.logger.Error("failed to complete MFA security rate limit", "error", err)
		}
	}, true
}

func (h *Handler) mfaStatus(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	status, err := h.api.GetStaffMFAStatus(r.Context(), identity.StaffID)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeJSON(w, http.StatusOK, staffMFASecurityStatusResponse{
		Enabled: status.Enabled, DeviceConnected: status.DeviceConnected,
		ConfiguredAt: status.ConfiguredAt, RecoveryCodesRemaining: status.RecoveryCodesRemaining,
		RecoveryCodesLastRotatedAt: status.RecoveryCodesLastRotatedAt,
		DeviceRotationPending: status.DeviceRotationPending,
		DeviceRotationID: status.DeviceRotationID,
		DeviceRotationExpiresAt: status.DeviceRotationExpiresAt,
	})
}

func (h *Handler) mfaDeviceRotationStart(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	var input staffMFADeviceRotationStartRequest
	if !decodeAdminJSON(w, r, &input) {
		return
	}
	input.CurrentTOTP = strings.TrimSpace(input.CurrentTOTP)
	if input.CurrentPassword == "" || len(input.CurrentPassword) > 1024 || len(input.CurrentTOTP) != 6 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	sessionHash, ok := staffMFASessionHash(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	finish, ok := h.beginMFASecurityAttempt(w, r, identity)
	if !ok {
		return
	}
	result, err := h.api.StartStaffMFADeviceRotation(r.Context(), identity.StaffID, sessionHash, input.CurrentPassword, input.CurrentTOTP)
	if errors.Is(err, service.ErrInvalidMFAReauthentication) {
		finish(LoginOutcomeFailure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_reauthentication"})
		return
	}
	if err != nil {
		finish(LoginOutcomeNeutral)
		writeServiceError(w, err, h.logger)
		return
	}
	finish(LoginOutcomeNeutral)
	writeJSON(w, http.StatusCreated, staffMFADeviceRotationStartResponse{
		RotationID: result.RotationID, TOTPSecret: result.TOTPSecret,
		TOTPUri: result.TOTPUri, ExpiresAt: result.ExpiresAt,
	})
}

func (h *Handler) mfaDeviceRotationComplete(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	var input staffMFADeviceRotationCompleteRequest
	if !decodeAdminJSON(w, r, &input) {
		return
	}
	input.NewTOTP = strings.TrimSpace(input.NewTOTP)
	if input.RotationID <= 0 || len(input.NewTOTP) != 6 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	sessionHash, ok := staffMFASessionHash(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	finish, ok := h.beginMFASecurityAttempt(w, r, identity)
	if !ok {
		return
	}
	codes, err := h.api.CompleteStaffMFADeviceRotation(r.Context(), identity.StaffID, input.RotationID, sessionHash, input.NewTOTP)
	if errors.Is(err, service.ErrInvalidMFACode) {
		finish(LoginOutcomeFailure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_new_totp"})
		return
	}
	if err != nil {
		finish(LoginOutcomeNeutral)
		writeServiceError(w, err, h.logger)
		return
	}
	finish(LoginOutcomeNeutral)
	writeJSON(w, http.StatusOK, staffMFARecoveryCodesResponse{RecoveryCodes: codes})
}

func (h *Handler) mfaDeviceRotationCancel(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	var input staffMFADeviceRotationCancelRequest
	if !decodeAdminJSON(w, r, &input) {
		return
	}
	if input.RotationID <= 0 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	sessionHash, ok := staffMFASessionHash(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	finish, ok := h.beginMFASecurityAttempt(w, r, identity)
	if !ok {
		return
	}
	if err := h.api.CancelStaffMFADeviceRotation(r.Context(), identity.StaffID, input.RotationID, sessionHash); err != nil {
		finish(LoginOutcomeNeutral)
		writeServiceError(w, err, h.logger)
		return
	}
	finish(LoginOutcomeNeutral)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) mfaRecoveryCodesRotate(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := identityFromRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	var input staffMFARecoveryCodesRotateRequest
	if !decodeAdminJSON(w, r, &input) {
		return
	}
	input.CurrentTOTP = strings.TrimSpace(input.CurrentTOTP)
	if input.CurrentPassword == "" || len(input.CurrentPassword) > 1024 || len(input.CurrentTOTP) != 6 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	sessionHash, ok := staffMFASessionHash(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	finish, ok := h.beginMFASecurityAttempt(w, r, identity)
	if !ok {
		return
	}
	codes, err := h.api.RotateStaffMFARecoveryCodes(r.Context(), identity.StaffID, sessionHash, input.CurrentPassword, input.CurrentTOTP)
	if errors.Is(err, service.ErrInvalidMFAReauthentication) {
		finish(LoginOutcomeFailure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_reauthentication"})
		return
	}
	if err != nil {
		finish(LoginOutcomeNeutral)
		writeServiceError(w, err, h.logger)
		return
	}
	finish(LoginOutcomeNeutral)
	writeJSON(w, http.StatusOK, staffMFARecoveryCodesResponse{RecoveryCodes: codes})
}

func (h *Handler) validateInternalSession(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !h.ready(w) || !requireJSON(w, r) {
		return
	}
	var input internalSessionValidateRequest
	if err := decodeJSONBody(w, r, &input, maxStaffLoginBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if input.SessionToken == "" || len(input.SessionToken) > 128 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	identity, err := h.api.AuthenticateSession(r.Context(), input.SessionToken)
	if errors.Is(err, service.ErrInvalidStaffSession) {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	if identity.StaffID <= 0 || identity.Email == "" || !identity.MFAAuthenticated ||
		identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	// Internal callers may forward the browser's CSRF header and cookie.
	// When either is present, require both to match this exact session.
	if internalCSRFCredentialsProvided(r) && !internalCSRFCredentialsMatch(r, identity) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "csrf_token_invalid"})
		return
	}
	if err := h.api.TouchSession(r.Context(), input.SessionToken, identity); err != nil {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	writeJSON(w, http.StatusOK, internalSessionIdentityResponse{
		StaffID: identity.StaffID, DisplayName: identity.DisplayName,
		Email: identity.Email, Roles: identity.Roles, Permissions: identity.Permissions,
		AuthorizationRevision: identity.AuthorizationRevision,
		ExpiresAt: identity.ExpiresAt,
		MustChangePassword: identity.MustChangePassword,
		MFAAuthenticated: identity.MFAAuthenticated,
	})
}
