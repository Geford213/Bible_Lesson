package identityaccess

import (
	"context"
	"errors"
	"testing"

	identityaccessapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

type studentAccessServiceStub struct {
	checkErr  error
	ensureErr error
	checkID   int64
	ensureID  int64
	checkCtx  context.Context
	ensureCtx context.Context
}

func (stub *studentAccessServiceStub) CheckActiveStudent(ctx context.Context, studentID int64) error {
	stub.checkCtx = ctx
	stub.checkID = studentID
	return stub.checkErr
}

func (stub *studentAccessServiceStub) EnsureActiveStudent(ctx context.Context, studentID int64) error {
	stub.ensureCtx = ctx
	stub.ensureID = studentID
	return stub.ensureErr
}

func TestStudentAccessAdapterForwardsAmbientContextAndStudentIdentity(t *testing.T) {
	ctx := context.WithValue(context.Background(), struct{}{}, "student-uow")
	identity := &studentAccessServiceStub{}
	adapter := NewStudentAccessAdapter(identity)

	if err := adapter.CheckActiveStudent(ctx, 42); err != nil {
		t.Fatalf("CheckActiveStudent() error = %v", err)
	}
	if identity.checkCtx != ctx || identity.checkID != 42 {
		t.Fatalf("preflight received context/id %v/%d, want original context/42", identity.checkCtx, identity.checkID)
	}

	if err := adapter.EnsureActiveStudent(ctx, 42); err != nil {
		t.Fatalf("EnsureActiveStudent() error = %v", err)
	}
	if identity.ensureCtx != ctx || identity.ensureID != 42 {
		t.Fatalf("transactional check received context/id %v/%d, want original context/42", identity.ensureCtx, identity.ensureID)
	}
}

func TestStudentAccessAdapterMapsIdentityFailures(t *testing.T) {
	tests := []struct {
		name     string
		identity error
		want     error
	}{
		{name: "missing student", identity: identityaccessapi.ErrNotFound, want: domain.ErrNotFound},
		{name: "inactive student", identity: identityaccessapi.ErrStudentInactive, want: domain.ErrStudentInactive},
		{name: "invalid state", identity: identityaccessapi.ErrInvalidState, want: domain.ErrInvalidState},
		{name: "invalid input", identity: identityaccessapi.ErrInvalidInput, want: domain.ErrInvalidIdentifier},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			identity := &studentAccessServiceStub{ensureErr: test.identity}
			adapter := NewStudentAccessAdapter(identity)
			if err := adapter.EnsureActiveStudent(context.Background(), 42); !errors.Is(err, test.want) {
				t.Fatalf("EnsureActiveStudent() error = %v, want errors.Is(_, %v)", err, test.want)
			}
		})
	}
}

func TestStudentAccessAdapterRejectsInvalidIDBeforeCallingIdentity(t *testing.T) {
	identity := &studentAccessServiceStub{}
	adapter := NewStudentAccessAdapter(identity)

	if err := adapter.CheckActiveStudent(context.Background(), 0); !errors.Is(err, domain.ErrInvalidIdentifier) {
		t.Fatalf("CheckActiveStudent(0) error = %v, want ErrInvalidIdentifier", err)
	}
	if err := adapter.EnsureActiveStudent(context.Background(), -1); !errors.Is(err, domain.ErrInvalidIdentifier) {
		t.Fatalf("EnsureActiveStudent(-1) error = %v, want ErrInvalidIdentifier", err)
	}
	if identity.checkID != 0 || identity.ensureID != 0 {
		t.Fatalf("invalid IDs reached Identity: check=%d ensure=%d", identity.checkID, identity.ensureID)
	}
}
