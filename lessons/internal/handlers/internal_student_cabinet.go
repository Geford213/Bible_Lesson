package handlers

import (
	"net/http"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

func (h *handlers) internalStudentCabinet(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID"))
	if !ok {
		return
	}
	cabinet, err := h.mini.deps.Cabinet.GetStudentCabinet(r.Context(), studentID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	if cabinet.Courses == nil {
		cabinet.Courses = []domain.StudentCabinetCourse{}
	}
	writeJSON(w, http.StatusOK, cabinet)
}
