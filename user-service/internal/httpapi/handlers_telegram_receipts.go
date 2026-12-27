package httpapi

import (
	"errors"
	"net/http"
	"strings"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type telegramUpdateReceiptRequest struct {
	BotKey string `json:"bot_key"`
	UpdateID int64 `json:"update_id"`
	Token string `json:"token,omitempty"`
}

func (s *Server) internalTelegramUpdateClaim(w http.ResponseWriter, r *http.Request) {
	if s.deps.TelegramUpdateReceipts == nil {
		writeError(w, http.StatusServiceUnavailable, "telegram_update_receipts_unavailable")
		return
	}
	var input telegramUpdateReceiptRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	input.BotKey = strings.TrimSpace(input.BotKey)
	if input.UpdateID <= 0 || (input.BotKey != "learning" && input.BotKey != "notifications") {
		writeError(w, http.StatusBadRequest, "invalid_update_receipt")
		return
	}
	token, claimed, processed, err := s.deps.TelegramUpdateReceipts.ClaimUpdate(r.Context(), input.BotKey, input.UpdateID)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"claimed": claimed,
		"processed": processed,
	})
}

func (s *Server) internalTelegramUpdateComplete(w http.ResponseWriter, r *http.Request) {
	if s.deps.TelegramUpdateReceipts == nil {
		writeError(w, http.StatusServiceUnavailable, "telegram_update_receipts_unavailable")
		return
	}
	var input telegramUpdateReceiptRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	input.BotKey = strings.TrimSpace(input.BotKey)
	input.Token = strings.TrimSpace(input.Token)
	if input.UpdateID <= 0 || input.Token == "" || (input.BotKey != "learning" && input.BotKey != "notifications") {
		writeError(w, http.StatusBadRequest, "invalid_update_receipt")
		return
	}
	if err := s.deps.TelegramUpdateReceipts.MarkUpdateProcessed(r.Context(), input.BotKey, input.UpdateID, input.Token); err != nil {
		if errors.Is(err, models.ErrConflict) || errors.Is(err, models.ErrInvalidState) {
			writeError(w, http.StatusConflict, "telegram_update_claim_lost")
			return
		}
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalTelegramUpdateRelease(w http.ResponseWriter, r *http.Request) {
	if s.deps.TelegramUpdateReceipts == nil {
		writeError(w, http.StatusServiceUnavailable, "telegram_update_receipts_unavailable")
		return
	}
	var input telegramUpdateReceiptRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	input.BotKey = strings.TrimSpace(input.BotKey)
	input.Token = strings.TrimSpace(input.Token)
	if input.UpdateID <= 0 || input.Token == "" || (input.BotKey != "learning" && input.BotKey != "notifications") {
		writeError(w, http.StatusBadRequest, "invalid_update_receipt")
		return
	}
	if err := s.deps.TelegramUpdateReceipts.ReleaseUpdateClaim(r.Context(), input.BotKey, input.UpdateID, input.Token); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
