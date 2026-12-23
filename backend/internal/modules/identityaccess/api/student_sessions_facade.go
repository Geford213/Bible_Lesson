package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// NewStudentSessionFacade adapts Mini App identity/session use cases to the
// public integration API without exposing Redis or cryptographic adapter types.
func NewStudentSessionFacade(useCases *application.StudentSessionService) StudentSessionService {
	return &studentSessionFacade{useCases: useCases}
}

type studentSessionFacade struct {
	useCases *application.StudentSessionService
}

var _ StudentSessionService = (*studentSessionFacade)(nil)

func (f *studentSessionFacade) CreateFromInitData(
	ctx context.Context,
	initData string,
) (StudentSessionGrant, error) {
	if f == nil || f.useCases == nil {
		return StudentSessionGrant{}, domain.ErrInvalidState
	}
	grant, err := f.useCases.CreateFromInitData(ctx, initData)
	if err != nil {
		return StudentSessionGrant{}, err
	}
	return StudentSessionGrant{Token: grant.Token, ExpiresAt: grant.ExpiresAt}, nil
}

func (f *studentSessionFacade) AuthenticateSession(
	ctx context.Context,
	token string,
) (StudentSession, error) {
	if f == nil || f.useCases == nil {
		return StudentSession{}, domain.ErrInvalidState
	}
	session, err := f.useCases.AuthenticateSession(ctx, token)
	if err != nil {
		return StudentSession{}, err
	}
	return StudentSession{
		User: VerifiedTelegramUser{
			ID:           int64(session.User.ID),
			FirstName:    session.User.FirstName,
			LastName:     session.User.LastName,
			Username:     session.User.Username,
			PhotoURL:     session.User.PhotoURL,
			LanguageCode: session.User.LanguageCode,
		},
		ExpiresAt: session.ExpiresAt,
	}, nil
}

func (f *studentSessionFacade) RevokeSession(ctx context.Context, token string) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.RevokeSession(ctx, token)
}

func (f *studentSessionFacade) RevokeAllForTelegramUser(ctx context.Context, telegramID int64) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.RevokeAllForTelegramUser(ctx, domain.TelegramUserID(telegramID))
}
