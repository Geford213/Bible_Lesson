package service

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type staffReferralTestStore struct {
	codes          map[int64]domain.StaffReferralCode
	getCalls       int
	readCalls      int
	assignment     domain.ReferralAssignmentResult
	assignmentCode string
	assignCalls    int
	assignErr      error
}

func (s *staffReferralTestStore) GetReferralCode(_ context.Context, staffID int64) (domain.StaffReferralCode, error) {
	s.readCalls++
	if existing, ok := s.codes[staffID]; ok {
		return existing, nil
	}
	return domain.StaffReferralCode{}, domain.ErrNotFound
}

func (s *staffReferralTestStore) GetOrCreateReferralCode(_ context.Context, staffID int64, candidate, curatorOnlyCandidate string) (domain.StaffReferralCode, error) {
	s.getCalls++
	if existing, ok := s.codes[staffID]; ok {
		return existing, nil
	}
	if s.codes == nil {
		s.codes = make(map[int64]domain.StaffReferralCode)
	}
	value := domain.StaffReferralCode{
		StaffID: staffID, Code: candidate, CuratorOnlyCode: curatorOnlyCandidate, CreatedAt: time.Now(),
	}
	s.codes[staffID] = value
	return value, nil
}

func (s *staffReferralTestStore) AssignStudentByReferral(_ context.Context, _ int64, code string) (domain.ReferralAssignmentResult, error) {
	s.assignCalls++
	s.assignmentCode = code
	return s.assignment, s.assignErr
}

func TestGetOrCreateReferralCodeReturnsStableShortCode(t *testing.T) {
	store := &staffReferralTestStore{}
	service := NewStaffReferralService(store)
	first, err := service.GetOrCreateReferralCode(context.Background(), 42)
	if err != nil {
		t.Fatalf("first GetOrCreateReferralCode() error = %v", err)
	}
	second, err := service.GetOrCreateReferralCode(context.Background(), 42)
	if err != nil {
		t.Fatalf("second GetOrCreateReferralCode() error = %v", err)
	}
	if first.Code != second.Code || first.CuratorOnlyCode != second.CuratorOnlyCode ||
		first.StaffID != 42 || second.StaffID != 42 {
		t.Fatalf("referral code must remain stable: first=%+v second=%+v", first, second)
	}
	if !validStaffReferralCode(first.Code) || !validStaffReferralCode(first.CuratorOnlyCode) ||
		first.Code == first.CuratorOnlyCode || !strings.HasPrefix(first.CuratorOnlyCode, "k_") ||
		first.Code == "c_42" || len(first.Code) != 64 || len(first.CuratorOnlyCode) != 64 {
		t.Fatalf("referral code must be a high-entropy token, got %q", first.Code)
	}
	if store.getCalls != 2 {
		t.Fatalf("store calls = %d, want 2", store.getCalls)
	}
}

func TestGetOrCreateReferralCodeRejectsInvalidStaffID(t *testing.T) {
	store := &staffReferralTestStore{}
	_, err := NewStaffReferralService(store).GetOrCreateReferralCode(context.Background(), 0)
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("GetOrCreateReferralCode() error = %v, want ErrInvalidInput", err)
	}
	if store.getCalls != 0 {
		t.Fatal("invalid staff ID reached the store")
	}
}

func TestAssignStudentByReferralValidatesCodeAndReturnsStoreResult(t *testing.T) {
	store := &staffReferralTestStore{assignment: domain.ReferralAssignmentResult{CuratorStaffID: 42, Assigned: true}}
	publisher := &conversationEventPublisherTestStub{}
	service := NewStaffReferralService(store, publisher)
	if _, err := service.AssignStudentByReferral(context.Background(), 11, "c_invalid"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid referral code error = %v, want ErrInvalidInput", err)
	}
	if store.assignCalls != 0 {
		t.Fatal("invalid referral code reached the store")
	}
	code := "c_" + hex.EncodeToString(make([]byte, staffReferralCodeBytes))
	result, err := service.AssignStudentByReferral(context.Background(), 11, code)
	if err != nil {
		t.Fatalf("AssignStudentByReferral() error = %v", err)
	}
	if store.assignCalls != 1 || store.assignmentCode != code || !result.Assigned || result.CuratorStaffID != 42 {
		t.Fatalf("unexpected referral assignment: result=%+v store=%+v", result, store)
	}
	if publisher.calls != 1 {
		t.Fatalf("a new referral assignment should publish one conversation event, got %d", publisher.calls)
	}

	store.assignment = domain.ReferralAssignmentResult{CuratorStaffID: 42, AlreadyAssigned: true}
	if _, err := service.AssignStudentByReferral(context.Background(), 11, code); err != nil {
		t.Fatalf("repeat referral assignment: %v", err)
	}
	store.assignErr = errors.New("database unavailable")
	if _, err := service.AssignStudentByReferral(context.Background(), 12, code); err == nil {
		t.Fatal("expected referral assignment persistence error")
	}
	if publisher.calls != 1 {
		t.Fatalf("idempotent or failed referral assignment must not publish an event, got %d", publisher.calls)
	}
}

func TestGetReferralCodeDoesNotCreateMissingCode(t *testing.T) {
	store := &staffReferralTestStore{}
	referrals := NewStaffReferralService(store)

	if _, err := referrals.GetReferralCode(context.Background(), 42); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetReferralCode() error = %v, want ErrNotFound", err)
	}
	if store.readCalls != 1 || store.getCalls != 0 || len(store.codes) != 0 {
		t.Fatalf("read-only lookup must not create a code: readCalls=%d createCalls=%d codes=%v",
			store.readCalls, store.getCalls, store.codes)
	}

	created, err := referrals.GetOrCreateReferralCode(context.Background(), 42)
	if err != nil {
		t.Fatalf("GetOrCreateReferralCode() error = %v", err)
	}
	read, err := referrals.GetReferralCode(context.Background(), 42)
	if err != nil {
		t.Fatalf("GetReferralCode(existing) error = %v", err)
	}
	if read != created || store.readCalls != 2 || store.getCalls != 1 {
		t.Fatalf("existing code lookup changed/refetched incorrectly: created=%+v read=%+v store=%+v",
			created, read, store)
	}
}

func TestAssignStudentByReferralAcceptsLegacyTelegramStartCodeFormat(t *testing.T) {
	store := &staffReferralTestStore{assignment: domain.ReferralAssignmentResult{
		CuratorStaffID: 42, Assigned: true,
	}}
	legacyCode := "c_" + strings.Repeat("A", 43)
	if !validStaffReferralCode(legacyCode) {
		t.Fatal("legacy 43-character Telegram referral payload must remain valid")
	}
	result, err := NewStaffReferralService(store).AssignStudentByReferral(context.Background(), 91, legacyCode)
	if err != nil {
		t.Fatalf("legacy referral code should remain compatible: %v", err)
	}
	if !result.Assigned || store.assignmentCode != legacyCode || store.assignCalls != 1 {
		t.Fatalf("legacy code did not reach the store unchanged: result=%+v store=%+v", result, store)
	}
	for _, invalid := range []string{
		"c_" + strings.Repeat("A", 42),
		"c_" + strings.Repeat("A", 42) + "!",
		"k_" + strings.Repeat("A", 43),
	} {
		if validStaffReferralCode(invalid) {
			t.Errorf("invalid legacy code %q was accepted", invalid)
		}
	}
}
