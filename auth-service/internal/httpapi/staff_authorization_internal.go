package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

const userServiceStaffAuthorizationAPIVersion = 1

type staffAuthorizationAPI interface {
	GetStaffAuthorizationSnapshot(context.Context, int64) (domain.StaffAuthorizationSnapshot, error)
	ListStaffRoles(context.Context) ([]domain.StaffRoleDefinition, error)
	GrantStaffRole(context.Context, int64, int64, string, string, int64) (int64, error)
	RevokeStaffRole(context.Context, int64, int64, string, string, int64) (int64, error)
}

type staffAuthorizationContractAPI interface {
	GetStaffAuthorizationSnapshot(context.Context, int64) (domain.StaffAuthorizationSnapshot, error)
	GrantStaffRoleWithMetadata(context.Context, int64, int64, string, string, string, string, int64) (domain.StaffAuthorizationSnapshot, error)
	RevokeStaffRoleWithMetadata(context.Context, int64, int64, string, string, string, string, int64) (domain.StaffAuthorizationSnapshot, error)
}

type staffAuthorizationCommandRequest struct {
	ActorStaffID                  int64  `json:"actor_staff_id"`
	CommandID                     string `json:"command_id"`
	ExpectedAuthorizationRevision int64  `json:"expected_authorization_revision"`
}

type userServiceStaffRoleCommandRequest struct {
	APIVersion                    int    `json:"api_version"`
	ActorStaffID                  int64  `json:"actor_staff_id"`
	ExpectedAuthorizationRevision int64  `json:"expected_authorization_revision"`
	TargetStaffID                 int64  `json:"target_staff_id"`
	RoleCode                      string `json:"role_code"`
	IdempotencyKey                string `json:"idempotency_key"`
	RequestID                     string `json:"request_id"`
	CorrelationID                 string `json:"correlation_id"`
}

// This response intentionally implements the User Service client DTO.
type userServiceStaffAuthorizationSnapshotResponse struct {
	APIVersion             int      `json:"api_version"`
	StaffID                int64    `json:"staff_id"`
	AuthStatus             string   `json:"auth_status"`
	RoleCodes              []string `json:"role_codes"`
	Permissions            []string `json:"permissions"`
	AuthorizationRevision    int64    `json:"authorization_revision"`
	CommandResultingRevision int64    `json:"command_resulting_revision,omitempty"`
	LoginEmail             string   `json:"login_email"`
}

func registerStaffAuthorizationInternal(mux *http.ServeMux, h *Handler) {
	const caller = "user-service"
	mux.Handle("GET /internal/v1/auth/staff/roles",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.listInternalStaffRoles)))
	mux.Handle("GET /internal/v1/auth/staff/accounts/{staffID}/authorization",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.getInternalStaffAuthorization)))

	// Canonical versioned contract consumed by User Service.
	mux.Handle("POST /internal/v1/auth/staff/authorization/roles/grant",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.grantUserServiceStaffRole)))
	mux.Handle("POST /internal/v1/auth/staff/authorization/roles/revoke",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.revokeUserServiceStaffRole)))

	// C3-A compatibility routes remain available during staged consumer cutover.
	mux.Handle("PUT /internal/v1/auth/staff/accounts/{staffID}/roles/{roleCode}",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.grantInternalStaffRole)))
	mux.Handle("DELETE /internal/v1/auth/staff/accounts/{staffID}/roles/{roleCode}",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.revokeInternalStaffRole)))
}

func (h *Handler) staffAuthorization() (staffAuthorizationAPI, bool) {
	api, ok := h.api.(staffAuthorizationAPI)
	return api, ok
}

func (h *Handler) staffAuthorizationContract() (staffAuthorizationContractAPI, bool) {
	api, ok := h.api.(staffAuthorizationContractAPI)
	return api, ok
}

func (h *Handler) listInternalStaffRoles(w http.ResponseWriter, r *http.Request) {
	api, ok := h.staffAuthorization()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_authorization_unavailable"})
		return
	}
	roles, err := api.ListStaffRoles(r.Context())
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"roles": roles})
}

func (h *Handler) getInternalStaffAuthorization(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	api, ok := h.staffAuthorizationContract()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_authorization_unavailable"})
		return
	}
	staffID, ok := parsePositiveID(r.PathValue("staffID"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_staff_id"})
		return
	}
	requestID := singleHeaderValue(r, "X-Request-ID")
	correlationID := singleHeaderValue(r, "X-Correlation-ID")
	if !singleHeaderEquals(r, "X-Contract-Version", "1") ||
		!validAuthorizationTraceID(requestID) || !validAuthorizationTraceID(correlationID) {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_authorization_contract_headers"})
		return
	}
	snapshot, err := api.GetStaffAuthorizationSnapshot(r.Context(), staffID)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeAuthorizationTraceHeaders(w, requestID, correlationID)
	writeJSON(w, http.StatusOK, authorizationSnapshotResponse(snapshot))
}

func (h *Handler) grantUserServiceStaffRole(w http.ResponseWriter, r *http.Request) {
	h.mutateUserServiceStaffRole(w, r, true)
}

func (h *Handler) revokeUserServiceStaffRole(w http.ResponseWriter, r *http.Request) {
	h.mutateUserServiceStaffRole(w, r, false)
}

func (h *Handler) mutateUserServiceStaffRole(w http.ResponseWriter, r *http.Request, grant bool) {
	setNoStoreHeaders(w)
	api, ok := h.staffAuthorizationContract()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_authorization_unavailable"})
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input userServiceStaffRoleCommandRequest
	if err := decodeJSONBody(w, r, &input, 4<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	roleCode := strings.TrimSpace(input.RoleCode)
	if input.APIVersion != userServiceStaffAuthorizationAPIVersion ||
		input.ActorStaffID <= 0 || input.TargetStaffID <= 0 ||
		input.ActorStaffID == input.TargetStaffID ||
		input.ExpectedAuthorizationRevision <= 0 ||
		roleCode == "" || roleCode != input.RoleCode || len(roleCode) > 63 ||
		!validAuthorizationIdempotencyKey(input.IdempotencyKey) ||
		!validAuthorizationTraceID(input.RequestID) ||
		!validAuthorizationTraceID(input.CorrelationID) ||
		!singleHeaderEquals(r, "X-Contract-Version", "1") ||
		!singleHeaderEquals(r, "Idempotency-Key", input.IdempotencyKey) ||
		!singleHeaderEquals(r, "X-Request-ID", input.RequestID) ||
		!singleHeaderEquals(r, "X-Correlation-ID", input.CorrelationID) {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_authorization_command"})
		return
	}

	var snapshot domain.StaffAuthorizationSnapshot
	var err error
	if grant {
		snapshot, err = api.GrantStaffRoleWithMetadata(
			r.Context(), input.ActorStaffID, input.TargetStaffID, roleCode,
			input.IdempotencyKey, input.RequestID, input.CorrelationID,
			input.ExpectedAuthorizationRevision,
		)
	} else {
		snapshot, err = api.RevokeStaffRoleWithMetadata(
			r.Context(), input.ActorStaffID, input.TargetStaffID, roleCode,
			input.IdempotencyKey, input.RequestID, input.CorrelationID,
			input.ExpectedAuthorizationRevision,
		)
	}
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeAuthorizationTraceHeaders(w, input.RequestID, input.CorrelationID)
	writeJSON(w, http.StatusOK, authorizationSnapshotResponse(snapshot))
}

func authorizationSnapshotResponse(snapshot domain.StaffAuthorizationSnapshot) userServiceStaffAuthorizationSnapshotResponse {
	roles := append([]string(nil), snapshot.Roles...)
	if roles == nil {
		roles = []string{}
	}
	permissions := append([]string(nil), snapshot.Permissions...)
	if permissions == nil {
		permissions = []string{}
	}
	return userServiceStaffAuthorizationSnapshotResponse{
		APIVersion: userServiceStaffAuthorizationAPIVersion,
		StaffID: snapshot.StaffID,
		AuthStatus: snapshot.AccountStatus,
		RoleCodes: roles,
		Permissions: permissions,
		AuthorizationRevision: snapshot.AuthorizationRevision,
		CommandResultingRevision: snapshot.CommandResultingRevision,
		LoginEmail: snapshot.LoginEmail,
	}
}

func singleHeaderValue(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

func singleHeaderEquals(r *http.Request, name, expected string) bool {
	values := r.Header.Values(name)
	return len(values) == 1 && values[0] == expected
}

func validAuthorizationTraceID(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '.' || char == '_' ||
			char == ':' || char == '-') {
			return false
		}
	}
	return true
}

func validAuthorizationIdempotencyKey(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !((char >= '0' && char <= '9') ||
			(char >= 'a' && char <= 'f') ||
			(char >= 'A' && char <= 'F')) {
			return false
		}
	}
	return true
}

func writeAuthorizationTraceHeaders(w http.ResponseWriter, requestID, correlationID string) {
	w.Header().Set("X-Request-ID", requestID)
	w.Header().Set("X-Correlation-ID", correlationID)
}

// The earlier endpoints remain available for the C3-A internal API while
// existing consumers transition to the versioned User Service contract.
func (h *Handler) grantInternalStaffRole(w http.ResponseWriter, r *http.Request) {
	h.mutateInternalStaffRole(w, r, true)
}

func (h *Handler) revokeInternalStaffRole(w http.ResponseWriter, r *http.Request) {
	h.mutateInternalStaffRole(w, r, false)
}

func (h *Handler) mutateInternalStaffRole(w http.ResponseWriter, r *http.Request, grant bool) {
	api, ok := h.staffAuthorization()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_authorization_unavailable"})
		return
	}
	targetID, ok := parsePositiveID(r.PathValue("staffID"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_staff_id"})
		return
	}
	roleCode := strings.TrimSpace(r.PathValue("roleCode"))
	if roleCode == "" || len(roleCode) > 63 || !requireJSON(w, r) {
		if roleCode == "" || len(roleCode) > 63 {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_role_code"})
		}
		return
	}
	var input staffAuthorizationCommandRequest
	if err := decodeJSONBody(w, r, &input, 4<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	if input.ActorStaffID <= 0 || len(input.CommandID) != 36 ||
		input.ExpectedAuthorizationRevision <= 0 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_authorization_command"})
		return
	}

	var revision int64
	var err error
	if grant {
		revision, err = api.GrantStaffRole(
			r.Context(), input.ActorStaffID, targetID, roleCode,
			input.CommandID, input.ExpectedAuthorizationRevision,
		)
	} else {
		revision, err = api.RevokeStaffRole(
			r.Context(), input.ActorStaffID, targetID, roleCode,
			input.CommandID, input.ExpectedAuthorizationRevision,
		)
	}
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"authorization_revision": revision})
}
