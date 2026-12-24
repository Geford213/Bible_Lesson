package main

import (
	"context"
	"errors"
	"testing"

	learningdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	mentorshipapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/api"
	mentorshipdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
)

type coordinatorPublicAPIStub struct {
	mentorshipapi.Mentorship
	result    mentorshipdomain.Coordinator
	err       error
	studentID int64
}

func (s *coordinatorPublicAPIStub) EnsureCourseCoordinator(_ context.Context, studentID int64) (mentorshipdomain.Coordinator, error) {
	s.studentID = studentID
	return s.result, s.err
}

func TestMentorshipCourseCoordinatorAdapterUsesPublicAPI(t *testing.T) {
	stub := &coordinatorPublicAPIStub{result: mentorshipdomain.Coordinator{StaffID: 73}}
	adapter := mentorshipCourseCoordinatorAdapter{module: stub}
	got, err := adapter.EnsureCourseCoordinator(context.Background(), learningdomain.StudentID(19))
	if err != nil || got.StaffID != 73 || stub.studentID != 19 {
		t.Fatalf("coordinator = %+v studentID=%d err=%v", got, stub.studentID, err)
	}
}

func TestMentorshipCourseCoordinatorAdapterMapsNoCurator(t *testing.T) {
	stub := &coordinatorPublicAPIStub{err: mentorshipdomain.ErrNoCurator}
	adapter := mentorshipCourseCoordinatorAdapter{module: stub}
	_, err := adapter.EnsureCourseCoordinator(context.Background(), learningdomain.StudentID(19))
	if !errors.Is(err, learningdomain.ErrNoCurator) {
		t.Fatalf("no-curator error = %v", err)
	}
}

func TestMentorshipCourseCoordinatorAdapterRejectsMissingCapabilities(t *testing.T) {
	adapter := mentorshipCourseCoordinatorAdapter{}
	if _, err := adapter.EnsureCourseCoordinator(context.Background(), learningdomain.StudentID(19)); !errors.Is(err, learningdomain.ErrInvalidState) {
		t.Fatalf("missing API error = %v", err)
	}
	if _, err := (mentorshipCourseCoordinatorAdapter{module: &coordinatorPublicAPIStub{}}).EnsureCourseCoordinator(context.Background(), 0); !errors.Is(err, learningdomain.ErrInvalidState) {
		t.Fatalf("invalid student error = %v", err)
	}
}
