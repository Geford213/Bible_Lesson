package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type staffManagementTestStore struct {
	listCalls    int
	listActorID  int64
	listErr      error
	assignCalls  int
	assignErr    error
	endCalls     int
	endErr       error
	labelCalls   int
	labelActorID int64
	labelStudent int64
	label        string
	labelErr     error
}

func (s *staffManagementTestStore) ListStudentsForStaff(_ context.Context, actorID int64) ([]domain.AdminStudent, error) {
	s.listCalls++
	s.listActorID = actorID
	return []domain.AdminStudent{}, s.listErr
}

func (s *staffManagementTestStore) AssignStudentCurator(context.Context, int64, int64, int64) error {
	s.assignCalls++
	return s.assignErr
}

func (s *staffManagementTestStore) EndStudentCuratorAssignment(context.Context, int64, int64) error {
	s.endCalls++
	return s.endErr
}

func (s *staffManagementTestStore) SetStudentLabel(_ context.Context, actorID, studentID int64, label string) error {
	s.labelCalls++
	s.labelActorID, s.labelStudent, s.label = actorID, studentID, label
	return s.labelErr
}

func TestListStudentsValidatesActorAndDelegates(t *testing.T) {
	store := &staffManagementTestStore{}
	management := NewStaffManagementService(store)

	students, err := management.ListStudents(context.Background(), 7)
	if err != nil {
		t.Fatalf("ListStudents() error = %v", err)
	}
	if students == nil || store.listCalls != 1 || store.listActorID != 7 {
		t.Fatalf("ListStudents() did not delegate correctly: students=%v store=%+v", students, store)
	}
}

func TestListStudentsRejectsInvalidActorBeforeStore(t *testing.T) {
	store := &staffManagementTestStore{}
	management := NewStaffManagementService(store)
	if _, err := management.ListStudents(context.Background(), 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("ListStudents() error = %v, want ErrInvalidInput", err)
	}
	if store.listCalls != 0 {
		t.Fatalf("invalid actor reached store %d times", store.listCalls)
	}
}

type conversationEventPublisherTestStub struct {
	calls int
}

func (s *conversationEventPublisherTestStub) PublishConversationChanged() {
	s.calls++
}

func TestStaffManagementPublishesConversationChangesAfterAssignmentMutations(t *testing.T) {
	store := &staffManagementTestStore{}
	publisher := &conversationEventPublisherTestStub{}
	management := NewStaffManagementService(store, publisher)

	if err := management.AssignCurator(context.Background(), 1, 2, 3); err != nil {
		t.Fatalf("AssignCurator() error = %v", err)
	}
	if store.assignCalls != 1 || publisher.calls != 1 {
		t.Fatalf("assignment should publish exactly once after persistence: store=%d events=%d", store.assignCalls, publisher.calls)
	}

	if err := management.EndCuratorAssignment(context.Background(), 1, 2); err != nil {
		t.Fatalf("EndCuratorAssignment() error = %v", err)
	}
	if store.endCalls != 1 || publisher.calls != 2 {
		t.Fatalf("ending assignment should publish exactly once: store=%d events=%d", store.endCalls, publisher.calls)
	}

	store.assignErr = errors.New("database unavailable")
	if err := management.AssignCurator(context.Background(), 1, 2, 4); err == nil {
		t.Fatal("expected assignment persistence error")
	}
	store.endErr = errors.New("database unavailable")
	if err := management.EndCuratorAssignment(context.Background(), 1, 2); err == nil {
		t.Fatal("expected unassignment persistence error")
	}
	if publisher.calls != 2 {
		t.Fatalf("failed assignment mutations must not publish events, got %d", publisher.calls)
	}
}

func TestSetStudentLabelTrimsAndPersistsInternalLabel(t *testing.T) {
	store := &staffManagementTestStore{}
	management := NewStaffManagementService(store)
	if err := management.SetStudentLabel(context.Background(), 7, 19, "  Ученик из Ростова  "); err != nil {
		t.Fatalf("SetStudentLabel() error = %v", err)
	}
	if store.labelCalls != 1 || store.labelActorID != 7 || store.labelStudent != 19 || store.label != "Ученик из Ростова" {
		t.Fatalf("unexpected persisted label arguments: %+v", store)
	}
	if err := management.SetStudentLabel(context.Background(), 7, 19, "   "); err != nil {
		t.Fatalf("empty label should clear the override: %v", err)
	}
	if store.label != "" {
		t.Fatalf("blank label should be normalized to empty string, got %q", store.label)
	}
}

func TestSetStudentLabelRejectsInvalidInputBeforeStore(t *testing.T) {
	store := &staffManagementTestStore{}
	management := NewStaffManagementService(store)
	tests := []struct {
		name               string
		actorID, studentID int64
		label              string
	}{
		{name: "missing actor", actorID: 0, studentID: 1, label: "Имя"},
		{name: "missing student", actorID: 1, studentID: 0, label: "Имя"},
		{name: "too long", actorID: 1, studentID: 1, label: strings.Repeat("я", 121)},
		{name: "multiline", actorID: 1, studentID: 1, label: "Имя\nвторая строка"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := management.SetStudentLabel(context.Background(), tt.actorID, tt.studentID, tt.label); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("SetStudentLabel() error = %v, want ErrInvalidInput", err)
			}
		})
	}
	if store.labelCalls != 0 {
		t.Fatalf("invalid labels unexpectedly reached store %d times", store.labelCalls)
	}
}
