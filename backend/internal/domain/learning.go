package domain

import learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"

// Learning's persistence model is the source of truth for enrollment and progress.
// These aliases preserve the existing transport/service compatibility surface.
type Enrollment = learningdomain.Enrollment
type StartEnrollmentParams = learningdomain.StartEnrollmentParams
type Progress = learningdomain.Progress
