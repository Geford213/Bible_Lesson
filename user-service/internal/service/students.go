package service

import (
	"context"
	"encoding/json"
	"strings"

	domain "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type StudentStore interface {
	EnsureByTelegramID(context.Context, domain.EnsureStudentParams) (domain.Student, error)
	GetByID(context.Context, int64) (domain.Student, error)
	GetByTelegramID(context.Context, int64) (domain.Student, error)
	UpdateProfile(context.Context, domain.UpdateStudentProfileParams) (domain.Student, error)
}

type StudentService struct {
	students StudentStore
}

func NewStudentService(students StudentStore) *StudentService {
	return &StudentService{students: students}
}

// EnsureByTelegramID безопасно повторяет регистрацию по стабильному Telegram ID.
func (s *StudentService) EnsureByTelegramID(ctx context.Context, params domain.EnsureStudentParams) (domain.Student, error) {
	params.DisplayName = strings.TrimSpace(params.DisplayName)
	if params.TelegramID <= 0 || params.DisplayName == "" {
		return domain.Student{}, domain.ErrInvalidInput
	}
	return s.students.EnsureByTelegramID(ctx, params)
}

type studentCuratorAssignmentEnsurer interface {
	EnsureCuratorAssigned(context.Context, int64) error
}

// EnsureCuratorAssigned preserves an existing curator assignment and balances
// only students who do not have an active assignment yet.
func (s *StudentService) EnsureCuratorAssigned(ctx context.Context, studentID int64) error {
	if s == nil || s.students == nil || studentID <= 0 {
		return domain.ErrInvalidInput
	}
	ensurer, ok := s.students.(studentCuratorAssignmentEnsurer)
	if !ok {
		return domain.ErrInvalidState
	}
	return ensurer.EnsureCuratorAssigned(ctx, studentID)
}

func (s *StudentService) GetByID(ctx context.Context, studentID int64) (domain.Student, error) {
	if studentID <= 0 {
		return domain.Student{}, domain.ErrInvalidInput
	}
	return s.students.GetByID(ctx, studentID)
}

func (s *StudentService) GetByTelegramID(ctx context.Context, telegramID int64) (domain.Student, error) {
	if telegramID <= 0 {
		return domain.Student{}, domain.ErrInvalidInput
	}
	return s.students.GetByTelegramID(ctx, telegramID)
}

func (s *StudentService) UpdateProfile(ctx context.Context, params domain.UpdateStudentProfileParams) (domain.Student, error) {
	params.DisplayName = strings.TrimSpace(params.DisplayName)
	if params.StudentID <= 0 || params.DisplayName == "" {
		return domain.Student{}, domain.ErrInvalidInput
	}
	return s.students.UpdateProfile(ctx, params)
}

type studentPrivacyStore interface {
	ExportPersonalData(context.Context, int64) (json.RawMessage, error)
	DeletePersonalData(context.Context, int64) error
}

// ExportPersonalData exposes the repository's RLS-scoped student data export.
func (s *StudentService) ExportPersonalData(ctx context.Context, studentID int64) (json.RawMessage, error) {
	if s == nil || s.students == nil || studentID <= 0 {
		return nil, domain.ErrInvalidInput
	}
	store, ok := s.students.(studentPrivacyStore)
	if !ok {
		return nil, domain.ErrInvalidState
	}
	return store.ExportPersonalData(ctx, studentID)
}

// DeletePersonalData removes only the student identified by the authenticated
// Mini App session. Ownership is enforced again by the repository's RLS scope.
func (s *StudentService) DeletePersonalData(ctx context.Context, studentID int64) error {
	if s == nil || s.students == nil || studentID <= 0 {
		return domain.ErrInvalidInput
	}
	store, ok := s.students.(studentPrivacyStore)
	if !ok {
		return domain.ErrInvalidState
	}
	return store.DeletePersonalData(ctx, studentID)
}


type studentCourseModePolicyReader interface {
	GetCourseModePolicy(context.Context, int64) (string, error)
}

type studentActiveCuratorReader interface {
	HasActiveCurator(context.Context, int64) (bool, error)
}

func (s *StudentService) CourseModePolicy(ctx context.Context, studentID int64) (string, error) {
	if s == nil || s.students == nil || studentID <= 0 {
		return "", domain.ErrInvalidInput
	}
	reader, ok := s.students.(studentCourseModePolicyReader)
	if !ok {
		return "", domain.ErrInvalidState
	}
	return reader.GetCourseModePolicy(ctx, studentID)
}

func (s *StudentService) HasActiveCurator(ctx context.Context, studentID int64) (bool, error) {
	if s == nil || s.students == nil || studentID <= 0 {
		return false, domain.ErrInvalidInput
	}
	reader, ok := s.students.(studentActiveCuratorReader)
	if !ok {
		return false, domain.ErrInvalidState
	}
	return reader.HasActiveCurator(ctx, studentID)
}


type studentActiveCuratorIDReader interface {
	GetActiveCuratorStaffID(context.Context, int64) (*int64, error)
}

func (s *StudentService) LearningContext(ctx context.Context, studentID int64) (domain.StudentLearningContext, error) {
	if s == nil || s.students == nil || studentID <= 0 {
		return domain.StudentLearningContext{}, domain.ErrInvalidInput
	}
	student, err := s.students.GetByID(ctx, studentID)
	if err != nil {
		return domain.StudentLearningContext{}, err
	}
	policy, err := s.CourseModePolicy(ctx, studentID)
	if err != nil {
		return domain.StudentLearningContext{}, err
	}
	reader, ok := s.students.(studentActiveCuratorIDReader)
	if !ok {
		return domain.StudentLearningContext{}, domain.ErrInvalidState
	}
	curatorID, err := reader.GetActiveCuratorStaffID(ctx, studentID)
	if err != nil {
		return domain.StudentLearningContext{}, err
	}
	return domain.StudentLearningContext{
		StudentID: student.ID,
		AccountStatus: student.AccountStatus,
		CourseModePolicy: policy,
		ActiveCuratorStaffID: curatorID,
	}, nil
}

func (s *StudentService) EnsureCuratorAssignment(ctx context.Context, studentID int64) (int64, error) {
	if s == nil || s.students == nil || studentID <= 0 {
		return 0, domain.ErrInvalidInput
	}
	if err := s.EnsureCuratorAssigned(ctx, studentID); err != nil {
		return 0, err
	}
	reader, ok := s.students.(studentActiveCuratorIDReader)
	if !ok {
		return 0, domain.ErrInvalidState
	}
	curatorID, err := reader.GetActiveCuratorStaffID(ctx, studentID)
	if err != nil {
		return 0, err
	}
	if curatorID == nil || *curatorID <= 0 {
		return 0, domain.ErrNoCurator
	}
	return *curatorID, nil
}
