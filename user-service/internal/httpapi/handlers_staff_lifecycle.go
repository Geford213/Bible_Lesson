package httpapi

import (
	"encoding/hex"
	"net/http"
	"strings"

	authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
	"github.com/Quantum103/Tele_arch/user-service/internal/middleware"
	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type staffCreateAccountRequest struct {
	DisplayName string `json:"display_name"`
	Email string `json:"email"`
	RoleCode string `json:"role_code"`
}

type staffCreateAccountResponse struct {
	Account models.StaffAccountSummary `json:"account"`
	TemporaryPassword string `json:"temporary_password"`
}

type staffSetStatusRequest struct {
	AccountStatus string `json:"account_status"`
}

type staffResetMFARequest struct {
	CurrentPassword string `json:"current_password"`
	TOTPCode string `json:"totp_code"`
	ConfirmationEmail string `json:"confirmation_email"`
	Reason string `json:"reason"`
}

func staffCreateIdempotencyKey(r *http.Request) (string, bool) {
	values := r.Header.Values("Idempotency-Key")
	// The caller must know and persist the key before the request. A key
	// generated inside this handler cannot be reused when the response is lost,
	// leaving an Auth-side inactive account that the client cannot resume.
	if len(values) != 1 {
		return "", false
	}
	key := strings.ToLower(strings.TrimSpace(values[0]))
	if len(key) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(key); err != nil {
		return "", false
	}
	return key, true
}

func staffAdminIdentity(w http.ResponseWriter, r *http.Request) (authclient.StaffIdentity, bool) {
	identity, ok := middleware.StaffIdentity(r)
	if !ok || identity.StaffID <= 0 {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return authclient.StaffIdentity{}, false
	}
	if !middleware.HasRole(identity, "administrator") {
		writeError(w, http.StatusForbidden, "insufficient_permissions")
		return authclient.StaffIdentity{}, false
	}
	return identity, true
}

func (s *Server) staffCreateAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	identity, ok := staffAdminIdentity(w, r)
	if !ok {
		return
	}
	var input staffCreateAccountRequest
	if !decodeJSONRequest(w, r, &input, 16<<10) {
		return
	}
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	input.Email = strings.TrimSpace(input.Email)
	input.RoleCode = strings.TrimSpace(input.RoleCode)
	idempotencyKey, ok := staffCreateIdempotencyKey(r)
	if !ok { writeError(w, http.StatusBadRequest, "invalid_idempotency_key"); return }
	created, err := s.deps.Management.CreateStaffAccountWithIdempotencyKey(r.Context(), identity.StaffID, input.DisplayName, input.Email, input.RoleCode, idempotencyKey)
	if err != nil {
		mapError(w, err)
		return
	}
	w.Header().Set("Idempotency-Key", idempotencyKey)
	writeJSON(w, http.StatusCreated, staffCreateAccountResponse{
		Account: created.Account,
		TemporaryPassword: created.TemporaryPassword,
	})
}

func (s *Server) staffSetAccountStatus(w http.ResponseWriter, r *http.Request) {
	identity, ok := staffAdminIdentity(w, r)
	if !ok {
		return
	}
	targetID, err := idParam(r, "staffID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_staff_id")
		return
	}
	var input staffSetStatusRequest
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	if err := s.deps.Management.SetAccountStatus(r.Context(), identity.StaffID, targetID, strings.TrimSpace(input.AccountStatus)); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) staffResetPassword(w http.ResponseWriter, r *http.Request) {
	identity, ok := staffAdminIdentity(w, r)
	if !ok {
		return
	}
	targetID, err := idParam(r, "staffID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_staff_id")
		return
	}
	temporaryPassword, err := s.deps.Management.ResetPassword(r.Context(), identity.StaffID, targetID)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"temporary_password": temporaryPassword})
}

func (s *Server) staffResetMFA(w http.ResponseWriter, r *http.Request) {
	identity, ok := staffAdminIdentity(w, r)
	if !ok {
		return
	}
	if !identity.MFAAuthenticated {
		writeError(w, http.StatusForbidden, "mfa_session_required")
		return
	}
	targetID, err := idParam(r, "staffID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_staff_id")
		return
	}
	cookie, err := r.Cookie("staff_session")
	if err != nil || cookie.Value == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var input staffResetMFARequest
	if !decodeJSONRequest(w, r, &input, 16<<10) {
		return
	}
	if input.CurrentPassword == "" || len(input.CurrentPassword) > 1024 ||
		len(strings.TrimSpace(input.TOTPCode)) != 6 ||
		strings.TrimSpace(input.ConfirmationEmail) == "" ||
		strings.TrimSpace(input.Reason) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.deps.Management.ResetStaffMFA(r.Context(), identity.StaffID, targetID,
		cookie.Value, input.CurrentPassword, strings.TrimSpace(input.TOTPCode),
		strings.TrimSpace(input.ConfirmationEmail), strings.TrimSpace(input.Reason)); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
