package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// StudentAccessRepository checks account eligibility. EnsureActiveStudent must
// reuse the ambient student transaction and lock the identity row until the
// owning Unit of Work commits or rolls back.
type StudentAccessRepository interface {
	CheckActiveStudent(context.Context, domain.StudentID) error
	EnsureActiveStudent(context.Context, domain.StudentID) error
}
