package authclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type ActorRLSContextRequest struct {
	SessionToken string `json:"session_token"`
	StaffID int64 `json:"staff_id"`
	AuthorizationRevision int64 `json:"authorization_revision"`
	TransactionID int64 `json:"transaction_id"`
	BackendPID int32 `json:"backend_pid"`
	Nonce string `json:"nonce"`
	RequestID string `json:"request_id"`
	CorrelationID string `json:"correlation_id"`
}

type actorRLSContextResponse struct {
	Token string `json:"token"`
}

// SignActorRLSContext delegates actor signing to Auth. User never receives the
// Auth signing key; Auth derives identity from the opaque staff session token
// and checks the requested revision against its authoritative database.
func (c *Client) SignActorRLSContext(ctx context.Context, input ActorRLSContextRequest) (string, error) {
	if c == nil || c.baseURL == "" || c.token == "" ||
		len(input.SessionToken) != 43 || input.StaffID <= 0 ||
		input.AuthorizationRevision <= 0 || input.TransactionID <= 0 ||
		input.BackendPID <= 0 || input.Nonce == "" ||
		input.RequestID == "" || input.CorrelationID == "" {
		return "", ErrInvalidInput
	}

	body, err := json.Marshal(input)
	if err != nil {
		return "", fmt.Errorf("%w: encode Auth actor context request: %v", ErrUnavailable, err)
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.baseURL+"/internal/v1/auth/rls-context/actor",
		bytes.NewReader(body),
	)
	if err != nil {
		return "", fmt.Errorf("%w: create Auth actor context request: %v", ErrUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Internal-Service-Token", c.token)
	req.Header.Set("X-Contract-Version", "1")
	req.Header.Set("X-Request-ID", input.RequestID)
	req.Header.Set("X-Correlation-ID", input.CorrelationID)

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return "", ErrUnauthorized
		case http.StatusForbidden:
			return "", ErrForbidden
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			return "", ErrInvalidInput
		case http.StatusConflict, http.StatusPreconditionFailed:
			return "", ErrAuthorizationRevisionConflict
		default:
			return "", fmt.Errorf("%w: Auth actor context endpoint returned HTTP %d", ErrUnavailable, resp.StatusCode)
		}
	}
	var output actorRLSContextResponse
	if err := json.NewDecoder(resp.Body).Decode(&output); err != nil {
		return "", fmt.Errorf("%w: invalid Auth actor context response", ErrUnavailable)
	}
	output.Token = strings.TrimSpace(output.Token)
	if output.Token == "" || len(output.Token) > 8192 {
		return "", fmt.Errorf("%w: Auth actor context response has an invalid token", ErrUnavailable)
	}
	return output.Token, nil
}
