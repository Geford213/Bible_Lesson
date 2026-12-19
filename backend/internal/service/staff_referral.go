package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

const (
	staffReferralCodePrefix            = "c_"
	staffReferralCuratorOnlyCodePrefix = "k_"
	staffReferralCodeBytes             = 31
)

type StaffReferralStore interface {
	GetReferralCode(context.Context, int64) (domain.StaffReferralCode, error)
	GetOrCreateReferralCode(context.Context, int64, string, string) (domain.StaffReferralCode, error)
	AssignStudentByReferral(context.Context, int64, string) (domain.ReferralAssignmentResult, error)
}

type StaffReferralService struct {
	store  StaffReferralStore
	events ConversationEventPublisher
}

func NewStaffReferralService(store StaffReferralStore, eventPublishers ...ConversationEventPublisher) *StaffReferralService {
	service := &StaffReferralService{store: store}
	if len(eventPublishers) > 0 {
		service.events = eventPublishers[0]
	}
	return service
}

func (s *StaffReferralService) GetReferralCode(ctx context.Context, staffID int64) (domain.StaffReferralCode, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return domain.StaffReferralCode{}, domain.ErrInvalidInput
	}
	return s.store.GetReferralCode(ctx, staffID)
}

func (s *StaffReferralService) GetOrCreateReferralCode(ctx context.Context, staffID int64) (domain.StaffReferralCode, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return domain.StaffReferralCode{}, domain.ErrInvalidInput
	}
	randomBytes := make([]byte, staffReferralCodeBytes)
	if _, err := rand.Read(randomBytes); err != nil {
		return domain.StaffReferralCode{}, errors.New("не удалось создать реферальный код координатора")
	}
	curatorOnlyRandomBytes := make([]byte, staffReferralCodeBytes)
	if _, err := rand.Read(curatorOnlyRandomBytes); err != nil {
		return domain.StaffReferralCode{}, errors.New("не удалось создать реферальный код координатора")
	}
	candidate := staffReferralCodePrefix + hex.EncodeToString(randomBytes)
	curatorOnlyCandidate := staffReferralCuratorOnlyCodePrefix + hex.EncodeToString(curatorOnlyRandomBytes)
	return s.store.GetOrCreateReferralCode(ctx, staffID, candidate, curatorOnlyCandidate)
}

func (s *StaffReferralService) AssignStudentByReferral(
	ctx context.Context,
	studentID int64,
	code string,
) (domain.ReferralAssignmentResult, error) {
	code = strings.TrimSpace(code)
	if s == nil || s.store == nil || studentID <= 0 || !validStaffReferralCode(code) {
		return domain.ReferralAssignmentResult{}, domain.ErrInvalidInput
	}
	result, err := s.store.AssignStudentByReferral(ctx, studentID, code)
	if err != nil {
		return domain.ReferralAssignmentResult{}, err
	}
	if result.Assigned && s.events != nil {
		s.events.PublishConversationChanged()
	}
	return result, nil
}

func validStaffReferralCode(code string) bool {
	if len(code) == len(staffReferralCodePrefix)+43 && strings.HasPrefix(code, staffReferralCodePrefix) {
		for _, char := range code[len(staffReferralCodePrefix):] {
			if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
				(char >= '0' && char <= '9') || char == '_' || char == '-' {
				continue
			}
			return false
		}
		return true
	}
	if len(code) != 2+staffReferralCodeBytes*2 ||
		(!strings.HasPrefix(code, staffReferralCodePrefix) &&
			!strings.HasPrefix(code, staffReferralCuratorOnlyCodePrefix)) {
		return false
	}
	encoded := code[2:]
	if len(encoded) != staffReferralCodeBytes*2 {
		return false
	}
	raw, err := hex.DecodeString(encoded)
	return err == nil && len(raw) == staffReferralCodeBytes && hex.EncodeToString(raw) == encoded
}
