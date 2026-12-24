package referrals

import (
	"context"
	"errors"
	"testing"

	referralsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/referrals/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

type courseModePolicyReaderStub struct {
	policy referralsapi.CourseModePolicy
	err    error
	ctx    context.Context
	id     int64
}

func (stub *courseModePolicyReaderStub) GetForStudent(
	ctx context.Context,
	studentID int64,
) (referralsapi.CourseModePolicy, error) {
	stub.ctx = ctx
	stub.id = studentID
	return stub.policy, stub.err
}

func TestCourseModePolicyReaderMapsReferralPolicyAndForwardsUoWContext(t *testing.T) {
	ctx := context.WithValue(context.Background(), struct{}{}, "student-uow")
	reader := &courseModePolicyReaderStub{policy: referralsapi.CourseModePolicyCuratorOnly}
	adapter := NewCourseModePolicyReader(reader)

	policy, err := adapter.GetCourseModePolicy(ctx, 42)
	if err != nil || policy != domain.CourseModePolicyCuratorOnly {
		t.Fatalf("GetCourseModePolicy() = %q, %v; want curator_only, nil", policy, err)
	}
	if reader.ctx != ctx || reader.id != 42 {
		t.Fatalf("Referrals received context/id %v/%d, want original context/42", reader.ctx, reader.id)
	}

	reader.policy = referralsapi.CourseModePolicyChoice
	policy, err = adapter.GetCourseModePolicy(ctx, 42)
	if err != nil || policy != domain.CourseModePolicyChoice {
		t.Fatalf("GetCourseModePolicy() = %q, %v; want choice, nil", policy, err)
	}
}

func TestCourseModePolicyReaderMapsErrorsAndRejectsUnknownValues(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error
	}{
		{name: "invalid input", err: referralsapi.ErrInvalidInput, want: domain.ErrInvalidIdentifier},
		{name: "invalid state", err: referralsapi.ErrInvalidState, want: domain.ErrInvalidState},
		{name: "invalid policy", err: referralsapi.ErrInvalidCourseModePolicy, want: domain.ErrInvalidCourseModePolicy},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adapter := NewCourseModePolicyReader(&courseModePolicyReaderStub{err: test.err})
			if _, err := adapter.GetCourseModePolicy(context.Background(), 42); !errors.Is(err, test.want) {
				t.Fatalf("GetCourseModePolicy() error = %v, want errors.Is(_, %v)", err, test.want)
			}
		})
	}

	adapter := NewCourseModePolicyReader(&courseModePolicyReaderStub{policy: "unexpected"})
	if _, err := adapter.GetCourseModePolicy(context.Background(), 42); !errors.Is(err, domain.ErrInvalidCourseModePolicy) {
		t.Fatalf("unknown policy error = %v, want ErrInvalidCourseModePolicy", err)
	}
}

func TestCourseModePolicyReaderRejectsInvalidIDBeforeReferralsCall(t *testing.T) {
	reader := &courseModePolicyReaderStub{}
	adapter := NewCourseModePolicyReader(reader)
	if _, err := adapter.GetCourseModePolicy(context.Background(), 0); !errors.Is(err, domain.ErrInvalidIdentifier) {
		t.Fatalf("GetCourseModePolicy(0) error = %v, want ErrInvalidIdentifier", err)
	}
	if reader.id != 0 {
		t.Fatalf("invalid student ID reached Referrals: %d", reader.id)
	}
}
