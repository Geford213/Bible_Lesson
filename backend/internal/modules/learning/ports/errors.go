package ports

import "errors"

var (
	// ErrNoCourseCoordinator means the Mentorship policy could not find an
	// eligible curator. It is intentionally distinct from infrastructure errors.
	ErrNoCourseCoordinator = errors.New("learning: no eligible course coordinator")
)
