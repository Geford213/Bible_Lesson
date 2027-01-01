package httpapi

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/Quantum103/Tele_arch/auth-service/internal/service"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type staffLifecycleAPI interface {
	ProvisionStaffAccount(context.Context, string, string) (service.StaffAccountProvision, error)
	ResetStaffPasswordWithIdempotencyKey(context.Context, int64, int64, string) (string, error)
	SetStaffAccountStatus(context.Context, int64, int64, string) error
	ResetStaffMFAByAdmin(context.Context, int64, int64, string, string, string, string, string) error
}

type provisionStaffAccountRequest struct {
	ActorStaffID  int64  `json:"actor_staff_id"`
	DisplayName   string `json:"display_name"`
	Email         string `json:"email"`
	RoleCode      string `json:"role_code"`
	IdempotencyKey string `json:"idempotency_key"`
}


type staffProvisioningActivationRequest struct {
	ActorStaffID int64 `json:"actor_staff_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

type staffLifecycleActorRequest struct {
	ActorStaffID int64 `json:"actor_staff_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

type staffLifecycleStatusRequest struct {
	ActorStaffID int64 `json:"actor_staff_id"`
	AccountStatus string `json:"account_status"`
}

type resetStaffMFAByAdminRequest struct {
	ActorStaffID int64 `json:"actor_staff_id"`
	SessionToken string `json:"session_token"`
	CurrentPassword string `json:"current_password"`
	TOTPCode string `json:"totp_code"`
	ConfirmationEmail string `json:"confirmation_email"`
	Reason string `json:"reason"`
}

func registerStaffLifecycleInternal(mux *http.ServeMux, h *Handler) {
	mux.Handle("GET /internal/v1/auth/staff/management-directory", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.listInternalStaffManagementDirectory)))
	mux.Handle("POST /internal/v1/auth/staff/bootstrap/administrator", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.bootstrapInternalAdministrator)))
	mux.Handle("POST /internal/v1/auth/staff/accounts/provision", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.provisionInternalStaffAccount)))
	mux.Handle("POST /internal/v1/auth/staff/accounts/provision-idempotent", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.provisionInternalStaffAccount)))
	mux.Handle("POST /internal/v1/auth/staff/accounts/{staffID}/password/reset", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.resetInternalStaffPassword)))
	mux.Handle("PATCH /internal/v1/auth/staff/accounts/{staffID}/status", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.setInternalStaffAccountStatus)))
	mux.Handle("POST /internal/v1/auth/staff/accounts/{staffID}/provisioning/activate", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.activateInternalStaffProvisioning)))
	mux.Handle("POST /internal/v1/auth/staff/accounts/{staffID}/mfa/reset", servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.resetInternalStaffMFA)))
}

func (h *Handler) staffLifecycle() (staffLifecycleAPI, bool) {
	api, ok := h.api.(staffLifecycleAPI)
	return api, ok
}

func (h *Handler) provisionInternalStaffAccount(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !requireJSON(w, r) {
		return
	}
	var input provisionStaffAccountRequest
	if err := decodeJSONBody(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}

	// Preserve the previous User->Auth internal contract during rolling
	// deployments. New User Service versions always supply all idempotency
	// fields and use the durable path below.
	if input.ActorStaffID == 0 && input.RoleCode == "" && input.IdempotencyKey == "" {
		legacyAPI, ok := h.staffLifecycle()
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_lifecycle_unavailable"})
			return
		}
		result, err := legacyAPI.ProvisionStaffAccount(r.Context(), input.DisplayName, input.Email)
		if err != nil {
			writeServiceError(w, err, h.logger)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"staff_id": result.StaffID,
			"temporary_password": result.TemporaryPassword,
			"account_status": "inactive",
		})
		return
	}

	api, ok := h.api.(interface {
		ProvisionStaffAccountWithIdempotencyKey(context.Context, int64, string, string, string, string) (service.StaffAccountProvision, error)
	})
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_lifecycle_unavailable"})
		return
	}
	if input.ActorStaffID <= 0 || (input.RoleCode != "administrator" && input.RoleCode != "curator") ||
		len(input.IdempotencyKey) != 64 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	result, err := api.ProvisionStaffAccountWithIdempotencyKey(
		r.Context(), input.ActorStaffID, input.DisplayName, input.Email, input.RoleCode, input.IdempotencyKey,
	)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"staff_id": result.StaffID,
		"temporary_password": result.TemporaryPassword,
		"account_status": "inactive",
	})
}

func (h *Handler) resetInternalStaffPassword(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, ok := h.staffLifecycle()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_lifecycle_unavailable"})
		return
	}
	targetID, ok := parsePositiveID(r.PathValue("staffID"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_staff_id"})
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input staffLifecycleActorRequest
	if err := decodeJSONBody(w, r, &input, 2<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	if input.ActorStaffID <= 0 || len(input.IdempotencyKey) != 64 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_idempotency_key"})
		return
	}
	if _, err := hex.DecodeString(input.IdempotencyKey); err != nil {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_idempotency_key"})
		return
	}
	temporary, err := api.ResetStaffPasswordWithIdempotencyKey(r.Context(), input.ActorStaffID, targetID, input.IdempotencyKey)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"temporary_password": temporary})
}

func (h *Handler) setInternalStaffAccountStatus(w http.ResponseWriter, r *http.Request) {
	api, ok := h.staffLifecycle()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_lifecycle_unavailable"})
		return
	}
	targetID, ok := parsePositiveID(r.PathValue("staffID"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_staff_id"})
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input staffLifecycleStatusRequest
	if err := decodeJSONBody(w, r, &input, 2<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	if err := api.SetStaffAccountStatus(r.Context(), input.ActorStaffID, targetID, strings.TrimSpace(input.AccountStatus)); err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) resetInternalStaffMFA(w http.ResponseWriter, r *http.Request) {
	api, ok := h.staffLifecycle()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_lifecycle_unavailable"})
		return
	}
	targetID, ok := parsePositiveID(r.PathValue("staffID"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_staff_id"})
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input resetStaffMFAByAdminRequest
	if err := decodeJSONBody(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if input.ActorStaffID <= 0 || input.SessionToken == "" || input.CurrentPassword == "" ||
		len(input.TOTPCode) != 6 || strings.TrimSpace(input.Reason) == "" {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	if err := api.ResetStaffMFAByAdmin(
		r.Context(), input.ActorStaffID, targetID, input.SessionToken,
		input.CurrentPassword, input.TOTPCode, input.ConfirmationEmail, input.Reason,
	); err != nil {
		if errors.Is(err, domain.ErrRateLimited) {
			writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
			return
		}
		writeServiceError(w, err, h.logger)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}


type staffBootstrapAPI interface {
	BootstrapAdministrator(context.Context, string, string) (service.StaffAdministratorBootstrap, error)
}

type bootstrapAdministratorRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *Handler) bootstrapInternalAdministrator(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, ok := h.api.(staffBootstrapAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_bootstrap_unavailable"})
		return
	}
	if !requireJSON(w, r) {
		return
	}

	var input bootstrapAdministratorRequest
	if err := decodeJSONBody(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	result, err := api.BootstrapAdministrator(r.Context(), input.Email, input.Password)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}

	response := map[string]any{
		"initialized": result.Initialized,
		"created":     result.Created,
	}
	if result.Initialized {
		response["staff_id"] = result.Snapshot.StaffID
		response["auth_status"] = result.Snapshot.AccountStatus
		response["role_codes"] = result.Snapshot.Roles
		response["permissions"] = result.Snapshot.Permissions
		response["authorization_revision"] = result.Snapshot.AuthorizationRevision
		response["login_email"] = result.Snapshot.LoginEmail
	}
	writeJSON(w, http.StatusOK, response)
}


// activateInternalStaffProvisioning runs the activation marker and account
// status change as one Auth transaction. Replays never reactivate a disabled account.
func (h *Handler) activateInternalStaffProvisioning(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, ok := h.api.(interface {
		ActivateStaffAccountForProvisioning(context.Context, int64, int64, string) (bool, error)
	})
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_lifecycle_unavailable"})
		return
	}
	targetID, ok := parsePositiveID(r.PathValue("staffID"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_staff_id"})
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input staffProvisioningActivationRequest
	if err := decodeJSONBody(w, r, &input, 2<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	if input.ActorStaffID <= 0 || len(input.IdempotencyKey) != 64 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	completed, err := api.ActivateStaffAccountForProvisioning(
		r.Context(), input.ActorStaffID, targetID, input.IdempotencyKey,
	)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"activation_completed": completed})
}


type staffManagementDirectoryAPI interface {
	ListStaffManagementAccounts(context.Context, int64) ([]domain.StaffManagementAccount, error)
}

func (h *Handler) listInternalStaffManagementDirectory(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	actorID, ok := parsePositiveID(r.URL.Query().Get("actor_staff_id"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_actor_staff_id"})
		return
	}
	api, ok := h.api.(staffManagementDirectoryAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_directory_unavailable"})
		return
	}
	accounts, err := api.ListStaffManagementAccounts(r.Context(), actorID)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	if accounts == nil {
		accounts = []domain.StaffManagementAccount{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"api_version": 1,
		"accounts": accounts,
	})
}
