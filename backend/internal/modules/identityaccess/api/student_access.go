package api

import "context"

// StudentAccessService is the public Identity capability for modules that
// must verify that a student account is currently active. EnsureActiveStudent
// requires the caller's ambient student Unit of Work and retains a row lock
// until that Unit of Work finishes.
type StudentAccessService interface {
	CheckActiveStudent(context.Context, int64) error
	EnsureActiveStudent(context.Context, int64) error
}
