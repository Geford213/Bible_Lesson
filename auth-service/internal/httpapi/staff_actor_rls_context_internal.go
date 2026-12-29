package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/Quantum103/Tele_arch/auth-service/internal/service"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type staffActorRLSContextAPI interface {
	SignActorRLSContext(
		context.Context,
		string,
		int64,
		int64,
		int64,
		int32,
		string,
		string,
		string,
	) (string, error)
}

type signActorRLSContextRequest struct {
	SessionToken string `json:"session_token"`
	StaffID int64 `json:"staff_id"`
	AuthorizationRevision int64 `json:"authorization_revision"`
	TransactionID int64 `json:"transaction_id"`
	BackendPID int32 `json:"backend_pid"`
	Nonce string `json:"nonce"`
	RequestID string `json:"request_id"`
	CorrelationID string `json:"correlation_id"`
}

type signActorRLSContextResponse struct {
	Token string `json:"token"`
}

func registerStaffActorRLSContextInternal(mux *http.ServeMux, h *Handler) {
	mux.Handle(
		"POST /internal/v1/auth/rls-context/actor",
		servicehttp.RequireInternalServiceToken(
			h.internalTokens,
			[]string{"user-service"},
			http.HandlerFunc(h.signInternalStaffActorRLSContext),
		),
	)
}

func (h *Handler) signInternalStaffActorRLSContext(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !requireJSON(w, r) {
		return
	}
	var input signActorRLSContextRequest
	if err := decodeJSONBody(w, r, &input, 4<<10); err != nil {
		writeDecodeError(w, err)
		return
	}
	if len(input.SessionToken) != 43 ||
		input.StaffID <= 0 ||
		input.AuthorizationRevision <= 0 ||
		input.TransactionID <= 0 ||
		input.BackendPID <= 0 ||
		!validRLSContextNonce(input.Nonce) ||
		!validAuthorizationTraceID(input.RequestID) ||
		!validAuthorizationTraceID(input.CorrelationID) ||
		!singleHeaderEquals(r, "X-Contract-Version", "1") ||
		!singleHeaderEquals(r, "X-Request-ID", input.RequestID) ||
		!singleHeaderEquals(r, "X-Correlation-ID", input.CorrelationID) {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_actor_rls_context_request"})
		return
	}

	api, ok := h.api.(staffActorRLSContextAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "actor_rls_context_signer_unavailable"})
		return
	}
	token, err := api.SignActorRLSContext(
		r.Context(),
		input.SessionToken,
		input.StaffID,
		input.AuthorizationRevision,
		input.TransactionID,
		input.BackendPID,
		input.Nonce,
		input.RequestID,
		input.CorrelationID,
	)
	if err != nil {
		if errors.Is(err, service.ErrInvalidStaffSession) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		writeServiceError(w, err, h.logger)
		return
	}
	w.Header().Set("X-Request-ID", input.RequestID)
	w.Header().Set("X-Correlation-ID", input.CorrelationID)
	writeJSON(w, http.StatusOK, signActorRLSContextResponse{Token: token})
}

func validRLSContextNonce(value string) bool {
	if len(value) < 16 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !((char >= 'a' && char <= 'z') ||
			(char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') ||
			char == '-' || char == '_') {
			return false
		}
	}
	return true
}
