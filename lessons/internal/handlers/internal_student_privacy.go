package handlers

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

type studentLearningPrivacyAPI interface {
	ExportStudentLearningData(context.Context, int64) (json.RawMessage, error)
	DeleteStudentLearningData(context.Context, int64) error
}

func (h *handlers) internalStudentPrivacyExport(w http.ResponseWriter, r *http.Request) {
	var input struct {
		StudentID int64 `json:"student_id"`
	}
	if err := decodeJSONBodyWithLimit(w, r, &input, 2<<10); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	api, ok := h.management.(studentLearningPrivacyAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "student_privacy_unavailable"})
		return
	}
	data, err := api.ExportStudentLearningData(r.Context(), input.StudentID)
	if err != nil {
		h.writeAPIError(w, err, "export student learning data")
		return
	}
	if !json.Valid(data) {
		h.writeAPIError(w, domain.ErrInvalidState, "validate student learning export")
		return
	}
	writeJSON(w, http.StatusOK, map[string]json.RawMessage{"data": data})
}

func (h *handlers) internalStudentPrivacyDelete(w http.ResponseWriter, r *http.Request) {
	var input struct {
		StudentID int64 `json:"student_id"`
	}
	if err := decodeJSONBodyWithLimit(w, r, &input, 2<<10); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	api, ok := h.management.(studentLearningPrivacyAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "student_privacy_unavailable"})
		return
	}
	if err := api.DeleteStudentLearningData(r.Context(), input.StudentID); err != nil {
		h.writeAPIError(w, err, "delete student learning data")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
