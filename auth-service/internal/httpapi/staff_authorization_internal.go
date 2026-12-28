package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type staffAuthorizationAPI interface {
	GetStaffAuthorizationSnapshot(context.Context, int64) (domain.StaffAuthorizationSnapshot, error)
	ListStaffRoles(context.Context) ([]domain.StaffRoleDefinition, error)
	GrantStaffRole(context.Context, int64, int64, string, string, int64) (int64, error)
	RevokeStaffRole(context.Context, int64, int64, string, string, int64) (int64, error)
}

type staffAuthorizationCommandRequest struct {
	ActorStaffID                 int64  `json:"actor_staff_id"`
	CommandID                    string `json:"command_id"`
	ExpectedAuthorizationRevision int64  `json:"expected_authorization_revision"`
}

func registerStaffAuthorizationInternal(mux *http.ServeMux, h *Handler) {
	const caller = "user-service"
	mux.Handle("GET /internal/v1/auth/staff/roles",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.listInternalStaffRoles)))
	mux.Handle("GET /internal/v1/auth/staff/accounts/{staffID}/authorization",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.getInternalStaffAuthorization)))
	mux.Handle("PUT /internal/v1/auth/staff/accounts/{staffID}/roles/{roleCode}",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.grantInternalStaffRole)))
	mux.Handle("DELETE /internal/v1/auth/staff/accounts/{staffID}/roles/{roleCode}",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{caller}, http.HandlerFunc(h.revokeInternalStaffRole)))
}

func (h *Handler) staffAuthorization() (staffAuthorizationAPI, bool) {
	api, ok := h.api.(staffAuthorizationAPI)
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
	api, ok := h.staffAuthorization()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "staff_authorization_unavailable"})
		return
	}
	staffID, ok := parsePositiveID(r.PathValue("staffID"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_staff_id"})
		return
	}
	snapshot, err := api.GetStaffAuthorizationSnapshot(r.Context(), staffID)
	if err != nil {
		writeServiceError(w, err, h.logger)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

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
