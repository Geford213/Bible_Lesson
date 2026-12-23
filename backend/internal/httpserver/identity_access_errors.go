package httpserver

import (
	"errors"

	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

func mapIdentityAccessError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, identityapi.ErrInvalidCredentials), errors.Is(err, identityapi.ErrUnauthenticated):
		return errInvalidStaffCredentials
	case errors.Is(err, identityapi.ErrInvalidSession), errors.Is(err, identityapi.ErrInvalidMiniAppSession):
		return errInvalidStaffSession
	case errors.Is(err, identityapi.ErrInvalidMFACode):
		return errInvalidMFACode
	default:
		return err
	}
}

func mapIdentityAccessReauthenticationError(err error) error {
	if errors.Is(err, identityapi.ErrInvalidCredentials) || errors.Is(err, identityapi.ErrInvalidMFACode) {
		return errInvalidMFAReauthentication
	}
	return mapIdentityAccessError(err)
}
