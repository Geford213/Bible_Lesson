package api

import (
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

// These errors are the stable failure vocabulary exposed to other modules.
// Callers must classify failures with errors.Is instead of depending on
// application or persistence error messages.
var (
	ErrNotFound     = errors.New("content not found")
	ErrInvalidInput = errors.New("invalid content input")
	ErrConflict     = errors.New("content conflict")
	ErrInvalidState = errors.New("content operation is invalid in the current state")
)

func mapError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, domain.ErrInvalidContent):
		return ErrInvalidInput
	case errors.Is(err, domain.ErrConflict):
		return ErrConflict
	case errors.Is(err, domain.ErrInvalidState):
		return ErrInvalidState
	default:
		return err
	}
}
