package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/ports"
)

type mentorshipStoreFake struct {
	ports.Store
	ensureCalls  int
	assignCalls  int
	endCalls     int
	reviewCalls  []domain.ReviewCommand
	answers      []domain.CuratorAnswer
	approveCalls int
	approveCount int
	approveErr   error
}

func (f *mentorshipStoreFake) EnsureStudentAssigned(context.Context, int64) error {
	f.ensureCalls++
	return nil
}
func (f *mentorshipStoreFake) AssignStudentCurator(context.Context, int64, int64, int64) error {
	f.assignCalls++
	return nil
}
func (f *mentorshipStoreFake) EndStudentCuratorAssignment(context.Context, int64, int64) error {
	f.endCalls++
	return nil
}
func (f *mentorshipStoreFake) ListLessonAnswers(context.Context, int64, int64, int64, int64) ([]domain.CuratorAnswer, error) {
	return f.answers, nil
}
func (f *mentorshipStoreFake) ApproveLesson(context.Context, int64, int64, int64, int64) (int, error) {
	f.approveCalls++
	return f.approveCount, f.approveErr
}
func (f *mentorshipStoreFake) ReviewAttempt(_ context.Context, p domain.ReviewCommand) (domain.Review, error) {
	f.reviewCalls = append(f.reviewCalls, p)
	return domain.Review{AnswerAttemptID: p.AttemptID, CuratorStaffID: p.CuratorStaffID, Decision: p.Decision, Feedback: p.Feedback}, nil
}

type coordinatorFake struct {
	domain.Coordinator
	err   error
	calls int
}

func (f *coordinatorFake) EnsureCourseCoordinator(context.Context, int64) (domain.Coordinator, error) {
	f.calls++
	return f.Coordinator, f.err
}

type eventsFake struct{ calls int }

func (f *eventsFake) PublishConversationChanged() { f.calls++ }

func TestEnsureStudentAssignedDelegatesAndPublishesConversationEvent(t *testing.T) {
	store := &mentorshipStoreFake{}
	events := &eventsFake{}
	service := NewService(store, &coordinatorFake{}, events)
	if err := service.EnsureStudentAssigned(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	if store.ensureCalls != 1 || events.calls != 1 {
		t.Fatalf("ensure=%d event=%d", store.ensureCalls, events.calls)
	}
	if err := service.EnsureStudentAssigned(context.Background(), 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid student error = %v", err)
	}
}

func TestAssignmentDelegatesAndPublishesConversationEvent(t *testing.T) {
	store := &mentorshipStoreFake{}
	events := &eventsFake{}
	service := NewService(store, &coordinatorFake{}, events)
	if err := service.AssignCurator(context.Background(), 1, 2, 3); err != nil {
		t.Fatal(err)
	}
	if store.assignCalls != 1 || events.calls != 1 {
		t.Fatalf("assign=%d event=%d", store.assignCalls, events.calls)
	}
	if err := service.EndCuratorAssignment(context.Background(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if store.endCalls != 1 || events.calls != 2 {
		t.Fatalf("end=%d event=%d", store.endCalls, events.calls)
	}
}

func TestReviewAndApproveLessonValidateAndDelegate(t *testing.T) {
	store := &mentorshipStoreFake{approveCount: 3}
	service := NewService(store, &coordinatorFake{}, nil)
	if _, err := service.ReviewAttempt(context.Background(), 0, 42, "approved", ""); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid staff error = %v", err)
	}
	if _, err := service.ApproveLesson(context.Background(), 0, 8, 9, 10); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid approve staff error = %v", err)
	}
	count, err := service.ApproveLesson(context.Background(), 7, 8, 9, 10)
	if err != nil || count != 3 || store.approveCalls != 1 || len(store.reviewCalls) != 0 {
		t.Fatalf("approve = %d, calls=%d reviewCalls=%+v err=%v", count, store.approveCalls, store.reviewCalls, err)
	}
}

func TestEnsureCourseCoordinatorUsesTransactionAwarePort(t *testing.T) {
	store := &mentorshipStoreFake{}
	coordinator := &coordinatorFake{Coordinator: domain.Coordinator{StaffID: 77}}
	service := NewService(store, coordinator, nil)
	got, err := service.EnsureCourseCoordinator(context.Background(), 9)
	if err != nil || got.StaffID != 77 || coordinator.calls != 1 {
		t.Fatalf("coordinator = %+v calls=%d err=%v", got, coordinator.calls, err)
	}
	if _, err := service.EnsureCourseCoordinator(context.Background(), 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid student error = %v", err)
	}
}
