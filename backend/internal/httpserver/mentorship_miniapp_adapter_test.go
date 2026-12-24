package httpserver

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	mentorshipapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/api"
)

type mentorshipAssignmentStub struct {
	mentorshipapi.Mentorship
	studentID int64
	err       error
}

func (s *mentorshipAssignmentStub) EnsureStudentAssigned(_ context.Context, studentID int64) error {
	s.studentID = studentID
	return s.err
}

func TestMentorshipMiniAppAssignmentProvisionerDelegates(t *testing.T) {
	stub := &mentorshipAssignmentStub{}
	provisioner := NewMentorshipMiniAppStudentAssignmentProvisioner(stub)
	if err := provisioner.EnsureCuratorAssigned(context.Background(), 42); err != nil {
		t.Fatal(err)
	}
	if stub.studentID != 42 {
		t.Fatalf("student ID = %d, want 42", stub.studentID)
	}
}

func TestMentorshipMiniAppAssignmentProvisionerMapsNoCurator(t *testing.T) {
	provisioner := NewMentorshipMiniAppStudentAssignmentProvisioner(
		&mentorshipAssignmentStub{err: mentorshipapi.ErrNoCurator},
	)
	if err := provisioner.EnsureCuratorAssigned(context.Background(), 42); !errors.Is(err, domain.ErrNoCurator) {
		t.Fatalf("mapped error = %v, want %v", err, domain.ErrNoCurator)
	}
}
