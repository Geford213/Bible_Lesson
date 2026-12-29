package service

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	domain "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type staffReferralTestStore struct {
	codes          map[int64]domain.StaffReferralCode
	getCalls       int
	readCalls      int
	assignment     domain.ReferralAssignmentResult
	assignmentCode string
	assignCalls    int
	assignErr      error

	lessonLink        domain.StaffLessonReferralLink
	lessonLinkErr     error
	lessonLinkCalls   int
	lessonStaffID     int64
	lessonCourseID    int64
	lessonID          int64
	lessonCode        string
	lessonAssignment  domain.LessonReferralAssignmentResult
	lessonAssignErr   error
	lessonAssignCalls int
	lessonAssignCode  string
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

func (s *staffReferralTestStore) CreateLessonReferralCode(
	_ context.Context, staffID, courseID, lessonID int64, code string,
) (domain.StaffLessonReferralLink, error) {
	s.lessonLinkCalls++
	s.lessonStaffID, s.lessonCourseID, s.lessonID, s.lessonCode = staffID, courseID, lessonID, code
	if s.lessonLinkErr != nil {
		return domain.StaffLessonReferralLink{}, s.lessonLinkErr
	}
	result := s.lessonLink
	result.Code = code
	result.CourseID = courseID
	result.LessonID = lessonID
	return result, nil
}

func (s *staffReferralTestStore) GetLessonReferralTarget(_ context.Context, code string) (domain.StaffLessonReferralLink, error) {
	if s.lessonLinkErr != nil {
		return domain.StaffLessonReferralLink{}, s.lessonLinkErr
	}
	if s.lessonLink.Code == "" || s.lessonLink.Code != code {
		return domain.StaffLessonReferralLink{}, domain.ErrNotFound
	}
	return s.lessonLink, nil
}

func (s *staffReferralTestStore) AssignStudentByLessonReferral(
	_ context.Context, _ int64, code string,
) (domain.LessonReferralAssignmentResult, error) {
	s.lessonAssignCalls++
	s.lessonAssignCode = code
	return s.lessonAssignment, s.lessonAssignErr
}

type lessonReferralCatalogTestStub struct {
	target domain.StaffLessonReferralLink
	err error
}

func (s *lessonReferralCatalogTestStub) GetPublishedLessonReferralTarget(_ context.Context, courseID, lessonID int64) (domain.StaffLessonReferralLink, error) {
	if s.err != nil {
		return domain.StaffLessonReferralLink{}, s.err
	}
	if s.target.CourseID != courseID || s.target.LessonID != lessonID {
		return domain.StaffLessonReferralLink{}, domain.ErrNotFound
	}
	return s.target, nil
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

func TestCreateLessonReferralLinkGeneratesOpaqueTelegramToken(t *testing.T) {
	store := &staffReferralTestStore{}
	referrals := NewStaffReferralService(store)
	referrals.SetLessonReferralCatalog(&lessonReferralCatalogTestStub{target: domain.StaffLessonReferralLink{
		CourseID: 10, LessonID: 100, CourseTitle: "Основы Библии", LessonTitle: "Начало изучения",
	}})
	result, err := referrals.CreateLessonReferralLink(context.Background(), 42, 10, 100)
	if err != nil {
		t.Fatalf("CreateLessonReferralLink() error = %v", err)
	}
	if len(result.Code) != 64 || !strings.HasPrefix(result.Code, "l_") ||
		!validStaffLessonReferralCode(result.Code) {
		t.Fatalf("lesson invitation token must fit Telegram's 64-character start parameter: %q", result.Code)
	}
	if store.lessonLinkCalls != 1 || store.lessonStaffID != 42 ||
		store.lessonCourseID != 10 || store.lessonID != 100 || store.lessonCode != result.Code {
		t.Fatalf("unexpected lesson referral store call: %+v", store)
	}
	if result.CourseTitle != "Основы Библии" || result.LessonTitle != "Начало изучения" {
		t.Fatalf("lesson title metadata was not preserved: %+v", result)
	}
}

func TestCreateLessonReferralLinkRejectsInvalidIDs(t *testing.T) {
	store := &staffReferralTestStore{}
	_, err := NewStaffReferralService(store).CreateLessonReferralLink(context.Background(), 42, 0, 100)
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid lesson referral input error = %v, want ErrInvalidInput", err)
	}
	if store.lessonLinkCalls != 0 {
		t.Fatal("invalid lesson referral input reached the store")
	}
}

func TestAssignStudentByLessonReferralValidatesTokenAndPublishesOnlyNewAssignment(t *testing.T) {
	code := "l_" + hex.EncodeToString(make([]byte, staffReferralCodeBytes))
	store := &staffReferralTestStore{
		lessonLink: domain.StaffLessonReferralLink{Code: code, CourseID: 10, LessonID: 100},
		lessonAssignment: domain.LessonReferralAssignmentResult{
			CuratorStaffID: 42, CourseID: 10, LessonID: 100, Assigned: true,
		},
	}
	publisher := &conversationEventPublisherTestStub{}
	referrals := NewStaffReferralService(store, publisher)
	referrals.SetLessonReferralCatalog(&lessonReferralCatalogTestStub{target: domain.StaffLessonReferralLink{
		CourseID: 10, LessonID: 100, CourseTitle: "Course", LessonTitle: "Lesson",
	}})
	if _, err := referrals.AssignStudentByLessonReferral(context.Background(), 11, "l_invalid"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid lesson referral token error = %v, want ErrInvalidInput", err)
	}
	if store.lessonAssignCalls != 0 {
		t.Fatal("invalid lesson referral token reached the store")
	}

	result, err := referrals.AssignStudentByLessonReferral(context.Background(), 11, code)
	if err != nil {
		t.Fatalf("AssignStudentByLessonReferral() error = %v", err)
	}
	if store.lessonAssignCalls != 1 || store.lessonAssignCode != code ||
		!result.Assigned || result.CuratorStaffID != 42 {
		t.Fatalf("unexpected lesson referral assignment: result=%+v store=%+v", result, store)
	}
	if publisher.calls != 1 {
		t.Fatalf("new lesson referral assignment should publish one event, got %d", publisher.calls)
	}

	store.lessonAssignment = domain.LessonReferralAssignmentResult{
		CuratorStaffID: 42, CourseID: 10, LessonID: 100, AlreadyAssigned: true,
	}
	if _, err := referrals.AssignStudentByLessonReferral(context.Background(), 11, code); err != nil {
		t.Fatalf("repeat lesson referral assignment: %v", err)
	}
	if publisher.calls != 1 {
		t.Fatalf("idempotent lesson referral must not publish a second event, got %d", publisher.calls)
	}
}


type conversationEventPublisherTestStub struct {
	calls int
}

func (s *conversationEventPublisherTestStub) PublishConversationChanged() {
	s.calls++
}
