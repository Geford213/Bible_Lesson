package domain

import "errors"

var (
	// ErrInvalidContent means that content does not satisfy a domain invariant.
	ErrInvalidContent = errors.New("invalid content")
)
