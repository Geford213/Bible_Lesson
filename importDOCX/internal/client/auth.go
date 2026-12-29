package client

import (
	"bytes"
	"context"
	"encoding/json"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	internalTokenHeader = "X-Internal-Service-Token"
	staffCSRFCookieName = "staff_csrf"
	staffSessionCookieName = "staff_session"
)

type StaffIdentity struct {
	StaffID            int64     `json:"staff_id"`
	DisplayName        string    `json:"display_name"`
	Email              string    `json:"email"`
	Roles              []string  `json:"roles"`
	ExpiresAt          time.Time `json:"expires_at"`
	MustChangePassword bool      `json:"must_change_password"`
	MFAAuthenticated   bool      `json:"mfa_authenticated"`
}

type AuthClient struct {
	baseURL string
	token   string
	http    *http.Client
}

func NewAuthClient(baseURL, token string, httpClient *http.Client) (*AuthClient, error) {
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(token) == "" {
		return nil, errors.New("Auth Service URL and internal token are required")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	} else {
		clone := *httpClient
		httpClient = &clone
	}
	// Internal credentials must never be forwarded to a redirect target.
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &AuthClient{baseURL: strings.TrimRight(baseURL, "/"), token: token, http: httpClient}, nil
}

// ValidateSession asks Auth Service to validate the opaque session. The cookie
// is never trusted as an identity or role assertion by this service.
func (c *AuthClient) ValidateSession(ctx context.Context, sessionToken, csrfHeader, csrfCookie string) (StaffIdentity, int, error) {
	if strings.TrimSpace(sessionToken) == "" ||
		(csrfHeader == "") != (csrfCookie == "") ||
		len(csrfHeader) > 128 || len(csrfCookie) > 128 ||
		(csrfHeader != "" && subtle.ConstantTimeCompare([]byte(csrfHeader), []byte(csrfCookie)) != 1) {
		return StaffIdentity{}, 0, errors.New("invalid session or CSRF credentials")
	}
	payload, err := json.Marshal(struct {
		SessionToken string `json:"session_token"`
	}{SessionToken: sessionToken})
	if err != nil {
		return StaffIdentity{}, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/internal/v1/auth/session/validate", bytes.NewReader(payload))
	if err != nil {
		return StaffIdentity{}, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set(internalTokenHeader, c.token)
	if csrfHeader != "" {
		req.Header.Set("X-CSRF-Token", csrfHeader)
		req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: csrfCookie})
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return StaffIdentity{}, 0, fmt.Errorf("Auth Service request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return StaffIdentity{}, resp.StatusCode, fmt.Errorf("read Auth Service response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return StaffIdentity{}, resp.StatusCode, fmt.Errorf("Auth Service rejected session with HTTP %d", resp.StatusCode)
	}
	var identity StaffIdentity
	if err := json.Unmarshal(body, &identity); err != nil {
		return StaffIdentity{}, resp.StatusCode, fmt.Errorf("decode Auth Service identity: %w", err)
	}
	return identity, resp.StatusCode, nil
}

func (c *AuthClient) Ready(ctx context.Context) error {
	return checkReady(ctx, c.http, c.baseURL)
}

func checkReady(ctx context.Context, httpClient *http.Client, baseURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/health/ready", nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("dependency readiness returned HTTP %d", resp.StatusCode)
	}
	return nil
}
