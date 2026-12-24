package httpserver

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

// StaffManagementAPI exposes only the operations needed by the staff/admin UI.
type StaffManagementAPI interface {
	ListStaffAccounts(context.Context, int64) ([]identityapi.StaffAccount, error)
	CreateStaffAccount(context.Context, int64, string, string, string) (identityapi.CreatedStaffAccount, error)
	ListStudents(context.Context, int64) ([]domain.AdminStudent, error)
	AssignCurator(context.Context, int64, int64, int64) error
	EndCuratorAssignment(context.Context, int64, int64) error
	SetAccountStatus(context.Context, int64, int64, string) error
	ResetPassword(context.Context, int64, int64) (string, error)
	ResetStaffMFAWithToken(context.Context, int64, int64, string, string, string, string, string) error
}

type staffPasswordAPI interface {
	ChangePassword(context.Context, int64, string, string) error
}

type staffCreateAccountRequest struct {
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	RoleCode    string `json:"role_code"`
}

type staffAccountResponse struct {
	ID                        int64      `json:"id"`
	DisplayName               string     `json:"display_name"`
	Email                     string     `json:"email"`
	AccountStatus             string     `json:"account_status"`
	Roles                     []string   `json:"roles"`
	MustChangePassword        bool       `json:"must_change_password"`
	MFAEnabled                bool       `json:"mfa_enabled"`
	MFALastResetAt            *time.Time `json:"mfa_last_reset_at,omitempty"`
	MFALastResetByDisplayName *string    `json:"mfa_last_reset_by,omitempty"`
	CreatedAt                 time.Time  `json:"created_at"`
}

type staffCreateAccountResponse struct {
	Account           staffAccountResponse `json:"account"`
	TemporaryPassword string               `json:"temporary_password"`
}

type staffAccountsResponse struct {
	Accounts []staffAccountResponse `json:"accounts"`
}

func mapStaffAccountResponse(account identityapi.StaffAccount) staffAccountResponse {
	return staffAccountResponse{
		ID: account.ID, DisplayName: account.DisplayName, Email: account.Email,
		AccountStatus: account.AccountStatus, Roles: append([]string(nil), account.Roles...),
		MustChangePassword: account.MustChangePassword, MFAEnabled: account.MFAEnabled,
		MFALastResetAt:            account.MFALastResetAt,
		MFALastResetByDisplayName: account.MFALastResetByDisplayName,
		CreatedAt:                 account.CreatedAt,
	}
}

type adminStudentsResponse struct {
	Students []domain.AdminStudent `json:"students"`
}

type assignStudentCuratorRequest struct {
	CuratorStaffID int64 `json:"curator_staff_id"`
}

type setStudentLabelRequest struct {
	Label *string `json:"label"`
}

type studentLabelUpdater interface {
	SetStudentLabel(context.Context, int64, int64, string) error
}

type changeStaffPasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type setStaffStatusRequest struct {
	AccountStatus string `json:"account_status"`
}

type resetStaffPasswordResponse struct {
	TemporaryPassword string `json:"temporary_password"`
}

type resetStaffMFARequest struct {
	CurrentPassword   string `json:"current_password"`
	TOTPCode          string `json:"totp_code"`
	ConfirmationEmail string `json:"confirmation_email"`
	Reason            string `json:"reason"`
}

func (h handlers) staffChangePassword(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	api, ok := h.staffAuth.(staffPasswordAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input changeStaffPasswordRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	if err := api.ChangePassword(r.Context(), identity.StaffID, input.CurrentPassword, input.NewPassword); err != nil {
		if errors.Is(err, errInvalidStaffCredentials) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_current_password"})
			return
		}
		h.writeAPIError(w, err, "сменить пароль сотрудника")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffListAccounts(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	if !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	accounts, err := h.management.ListStaffAccounts(r.Context(), identity.StaffID)
	if err != nil {
		h.writeAPIError(w, err, "получить список сотрудников")
		return
	}
	responses := make([]staffAccountResponse, 0, len(accounts))
	for _, account := range accounts {
		responses = append(responses, mapStaffAccountResponse(account))
	}
	writeJSON(w, http.StatusOK, staffAccountsResponse{Accounts: responses})
}

func (h handlers) staffCreateAccount(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffCreateAccountRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	input.Email = strings.TrimSpace(input.Email)
	input.RoleCode = strings.TrimSpace(input.RoleCode)
	created, err := h.management.CreateStaffAccount(r.Context(), identity.StaffID, input.DisplayName, input.Email, input.RoleCode)
	if err != nil {
		h.writeAPIError(w, err, "создать учётную запись сотрудника")
		return
	}
	// Временный пароль возвращается только этому администратору и только в ответе создания.
	writeJSON(w, http.StatusCreated, staffCreateAccountResponse{
		Account: mapStaffAccountResponse(created.Account), TemporaryPassword: created.TemporaryPassword,
	})
}

func (h handlers) staffSetAccountStatus(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	targetID, ok := parsePositiveID(w, r.PathValue("staffID"))
	if !ok {
		return
	}
	if targetID == identity.StaffID {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "self_status_change_forbidden"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input setStaffStatusRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	if err := h.management.SetAccountStatus(r.Context(), identity.StaffID, targetID, strings.TrimSpace(input.AccountStatus)); err != nil {
		h.writeAPIError(w, err, "изменить статус сотрудника")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffResetPassword(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	targetID, ok := parsePositiveID(w, r.PathValue("staffID"))
	if !ok {
		return
	}
	temporaryPassword, err := h.management.ResetPassword(r.Context(), identity.StaffID, targetID)
	if err != nil {
		h.writeAPIError(w, err, "сбросить пароль сотрудника")
		return
	}
	writeJSON(w, http.StatusOK, resetStaffPasswordResponse{TemporaryPassword: temporaryPassword})
}

func (h handlers) staffResetMFA(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	if !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	if !identity.MFAAuthenticated {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "mfa_session_required"})
		return
	}
	targetID, ok := parsePositiveID(w, r.PathValue("staffID"))
	if !ok {
		return
	}
	if targetID == identity.StaffID {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "self_mfa_reset_forbidden"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input resetStaffMFARequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	sessionCookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || sessionCookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	input.TOTPCode = strings.TrimSpace(input.TOTPCode)
	if input.CurrentPassword == "" || len(input.CurrentPassword) > 1024 || len(input.TOTPCode) != 6 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	finish, allowed := h.beginStaffMFASecurityAttempt(w, r, identity)
	if !allowed {
		return
	}
	err = h.management.ResetStaffMFAWithToken(
		r.Context(), identity.StaffID, targetID, sessionCookie.Value,
		input.CurrentPassword, input.TOTPCode, input.ConfirmationEmail, input.Reason,
	)
	if errors.Is(err, errInvalidMFAReauthentication) {
		finish(LoginOutcomeFailure)
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_reauthentication"})
		return
	}
	if err != nil {
		finish(LoginOutcomeNeutral)
		h.writeAPIError(w, err, "сбросить MFA сотрудника")
		return
	}
	finish(LoginOutcomeNeutral)
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffListStudents(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	students, err := h.management.ListStudents(r.Context(), identity.StaffID)
	if err != nil {
		h.writeAPIError(w, err, "получить список учеников")
		return
	}
	if students == nil {
		students = []domain.AdminStudent{}
	}
	writeJSON(w, http.StatusOK, adminStudentsResponse{Students: students})
}

func (h handlers) staffAssignStudentCurator(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	studentID, ok := parsePositiveID(w, r.PathValue("studentID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input assignStudentCuratorRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	if input.CuratorStaffID <= 0 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_input"})
		return
	}
	if err := h.management.AssignCurator(r.Context(), identity.StaffID, studentID, input.CuratorStaffID); err != nil {
		h.writeAPIError(w, err, "назначить куратора ученику")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffEndStudentCuratorAssignment(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(staffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	studentID, ok := parsePositiveID(w, r.PathValue("studentID"))
	if !ok {
		return
	}
	if err := h.management.EndCuratorAssignment(r.Context(), identity.StaffID, studentID); err != nil {
		h.writeAPIError(w, err, "завершить назначение куратора")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeInvalidAdminRequest(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		return
	}
	writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
}

// staffSetStudentLabel updates the staff-facing label while the repository rechecks
// that the actor is an administrator or the student's currently assigned curator.
func (h handlers) staffSetStudentLabel(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity := staffIdentityFromRequest(r)
	if identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	studentID, ok := parsePositiveID(w, r.PathValue("studentID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input setStudentLabelRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	if input.Label == nil {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_input"})
		return
	}
	updater, ok := h.management.(studentLabelUpdater)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "student_label_unavailable"})
		return
	}
	if err := updater.SetStudentLabel(r.Context(), identity.StaffID, studentID, *input.Label); err != nil {
		h.writeAPIError(w, err, "изменить внутреннюю подпись ученика")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
