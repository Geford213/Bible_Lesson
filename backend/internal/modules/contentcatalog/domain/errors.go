package domain

import "errors"

var (
	// ErrInvalidContent means that content does not satisfy a domain invariant.
	ErrInvalidContent = errors.New("invalid content")
	ErrNotFound       = errors.New("content not found")
	ErrConflict       = errors.New("content conflict")
	ErrInvalidState   = errors.New("content operation is invalid in the current state")
)
